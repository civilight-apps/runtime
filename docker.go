package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"golang.org/x/term"
)

func rootlessHost() (string, error) {
	if host := os.Getenv("DOCKER_HOST"); host != "" {
		socket, ok := strings.CutPrefix(host, "unix://")
		if !ok || !filepath.IsAbs(socket) {
			return "", errors.New("DOCKER_HOST must be a local Unix socket (unix:///absolute/path)")
		}
		return host, nil
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = fmt.Sprintf("/run/user/%d", os.Geteuid())
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("XDG_RUNTIME_DIR must be an absolute path")
	}
	return "unix://" + filepath.Join(dir, "docker.sock"), nil
}

func bindSource(source string) (string, error) {
	if source == "~" || strings.HasPrefix(source, "~/") {
		source = "${HOME}" + source[1:]
	}
	var unset string
	expanded := os.Expand(source, func(name string) string {
		if name == "$" {
			return "$"
		}
		value, ok := os.LookupEnv(name)
		if !ok || value == "" {
			unset = name
		}
		return value
	})
	if unset != "" {
		return "", fmt.Errorf("bind source %q: environment variable %s is unset or empty", source, unset)
	}
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("bind source %q must expand to an absolute path", source)
	}
	return expanded, nil
}

func containerOptions(app appSpec, args []string, tty bool) (client.ContainerCreateOptions, error) {
	config := &container.Config{
		Image:        app.Image,
		Cmd:          args,
		WorkingDir:   app.WorkingDir,
		Labels:       map[string]string{"app-runtime.id": app.ID},
		Tty:          tty,
		OpenStdin:    true,
		StdinOnce:    true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
	}
	if terminal := os.Getenv("TERM"); tty && terminal != "" {
		if _, overridden := app.Env["TERM"]; !overridden {
			config.Env = append(config.Env, "TERM="+terminal)
		}
	}
	for name, value := range app.Env {
		config.Env = append(config.Env, name+"="+value)
	}
	host := &container.HostConfig{
		AutoRemove:  true,
		NetworkMode: container.NetworkMode(app.Network),
	}
	if tty {
		if width, height, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
			host.ConsoleSize = [2]uint{uint(height), uint(width)}
		}
	}
	for _, bind := range app.Mounts {
		source, err := bindSource(bind.Source)
		if err != nil {
			return client.ContainerCreateOptions{}, err
		}
		host.Mounts = append(host.Mounts, mount.Mount{
			Type:        mount.TypeBind,
			Source:      source,
			Target:      path.Clean(bind.Target),
			ReadOnly:    bind.ReadOnly,
			BindOptions: &mount.BindOptions{CreateMountpoint: true},
		})
	}
	for _, volume := range app.Volumes {
		host.Mounts = append(host.Mounts, mount.Mount{
			Type:     mount.TypeVolume,
			Source:   volume.dockerName(app.ID),
			Target:   path.Clean(volume.Target),
			ReadOnly: volume.ReadOnly,
		})
	}
	return client.ContainerCreateOptions{Config: config, HostConfig: host}, nil
}

func ensureImage(ctx context.Context, engine *client.Client, image string) error {
	_, err := engine.ImageInspect(ctx, image)
	if err == nil {
		return nil
	}
	if !errdefs.IsNotFound(err) {
		return fmt.Errorf("inspect image %s: %w", image, err)
	}
	fmt.Fprintf(os.Stderr, "Pulling %s\n", image)
	pull, err := engine.ImagePull(ctx, image, client.ImagePullOptions{})
	if err == nil {
		err = pull.Wait(ctx)
	}
	if err != nil {
		return fmt.Errorf("pull image %s: %w", image, err)
	}
	return nil
}

func runContainer(ctx context.Context, app appSpec, args []string) (int, error) {
	tty := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	options, err := containerOptions(app, args, tty)
	if err != nil {
		return 0, err
	}
	host, err := rootlessHost()
	if err != nil {
		return 0, err
	}
	engine, err := client.New(client.WithHost(host))
	if err != nil {
		return 0, err
	}
	defer engine.Close()

	info, err := engine.Info(ctx, client.InfoOptions{})
	if err != nil {
		return 0, fmt.Errorf("connect to Rootless Docker at %s: %w", host, err)
	}
	if !slices.Contains(info.Info.SecurityOptions, "name=rootless") {
		return 0, fmt.Errorf("Docker daemon at %s is not running in rootless mode", host)
	}
	if err := ensureImage(ctx, engine, app.Image); err != nil {
		return 0, err
	}

	created, err := engine.ContainerCreate(ctx, options)
	if err != nil {
		return 0, fmt.Errorf("create container: %w", err)
	}
	id := created.ID
	for _, warning := range created.Warnings {
		fmt.Fprintf(os.Stderr, "Docker: %s\n", warning)
	}

	code, err := attachAndRun(ctx, engine, id, tty)
	if err != nil {
		// AutoRemove covers normal exits. Also remove a container that never
		// started or was interrupted, using a context independent of the run.
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, removeErr := engine.ContainerRemove(cleanup, id, client.ContainerRemoveOptions{
			Force: true, RemoveVolumes: true,
		})
		if removeErr != nil && !errdefs.IsNotFound(removeErr) {
			err = errors.Join(err, fmt.Errorf("remove container %s: %w", id, removeErr))
		}
	}
	return code, err
}

func attachAndRun(ctx context.Context, engine *client.Client, id string, tty bool) (int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	attach, err := engine.ContainerAttach(ctx, id, client.ContainerAttachOptions{
		Stream: true, Stdin: true, Stdout: true, Stderr: true,
	})
	if err != nil {
		return 0, fmt.Errorf("attach to container: %w", err)
	}
	defer attach.Close()

	if tty {
		fd := int(os.Stdin.Fd())
		state, err := term.MakeRaw(fd)
		if err != nil {
			return 0, fmt.Errorf("configure terminal: %w", err)
		}
		defer term.Restore(fd, state)
	}

	// Subscribe before starting so even an immediately exiting auto-removed
	// container has a wait result and its output is captured.
	wait := engine.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	select {
	case err := <-wait.Error:
		return 0, fmt.Errorf("subscribe to container exit: %w", err)
	default:
	}
	if _, err := engine.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return 0, fmt.Errorf("start container: %w", err)
	}
	if tty {
		monitorTerminalSize(ctx, engine, id)
	}

	go func() {
		io.Copy(attach.Conn, os.Stdin)
		attach.CloseWrite()
	}()
	output := make(chan error, 1)
	go func() {
		if tty {
			_, err := io.Copy(os.Stdout, attach.Reader)
			output <- err
		} else {
			_, err := stdcopy.StdCopy(os.Stdout, os.Stderr, attach.Reader)
			output <- err
		}
	}()

	results := wait.Result
	stream := (<-chan error)(output)
	var code int
	for results != nil || stream != nil {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case err := <-wait.Error:
			return 0, fmt.Errorf("wait for container: %w", err)
		case result := <-results:
			if result.Error != nil {
				return 0, errors.New(result.Error.Message)
			}
			code = int(result.StatusCode)
			results = nil
		case err := <-stream:
			if err != nil {
				return 0, fmt.Errorf("read container output: %w", err)
			}
			stream = nil
		}
	}
	return code, nil
}

func monitorTerminalSize(ctx context.Context, engine *client.Client, id string) {
	resizes := make(chan os.Signal, 1)
	signal.Notify(resizes, syscall.SIGWINCH)
	go func() {
		defer signal.Stop(resizes)
		for {
			select {
			case <-ctx.Done():
				return
			case <-resizes:
				width, height, err := term.GetSize(int(os.Stdout.Fd()))
				if err == nil {
					engine.ContainerResize(ctx, id, client.ContainerResizeOptions{
						Width: uint(width), Height: uint(height),
					})
				}
			}
		}
	}()
}
