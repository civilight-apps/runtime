package main

import (
	_ "crypto/sha256" // Register digest algorithms used in image references.
	_ "crypto/sha512"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/distribution/reference"
	"go.yaml.in/yaml/v3"
)

type manifest struct {
	Apps map[string]appSpec `yaml:"apps"`
}

type appSpec struct {
	Image      string            `yaml:"image"`
	Network    string            `yaml:"network"`
	WorkingDir string            `yaml:"working_dir"`
	Env        map[string]string `yaml:"env"`
	Mounts     []mountSpec       `yaml:"mounts"`
	Volumes    []volumeSpec      `yaml:"volumes"`

	ID string `yaml:"-"`
}

type mountSpec struct {
	Source   string `yaml:"source"`
	Target   string `yaml:"target"`
	ReadOnly bool   `yaml:"read_only"`
}

type volumeSpec struct {
	Name     string `yaml:"name"`
	Target   string `yaml:"target"`
	ReadOnly bool   `yaml:"read_only"`
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func loadManifest() (manifest, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return manifest{}, err
	}
	file := filepath.Join(dir, "apps.yaml")
	f, err := os.Open(file)
	if err != nil {
		return manifest{}, err
	}
	defer f.Close()

	config, err := parseManifest(f)
	if err != nil {
		return manifest{}, fmt.Errorf("%s: %w", file, err)
	}
	return config, nil
}

func parseManifest(r io.Reader) (manifest, error) {
	decoder := yaml.NewDecoder(r)
	decoder.KnownFields(true)
	var config manifest
	if err := decoder.Decode(&config); err != nil {
		return manifest{}, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		if err != nil {
			return manifest{}, err
		}
		return manifest{}, errors.New("expected a single YAML document")
	}
	if config.Apps == nil {
		return manifest{}, errors.New("missing apps mapping")
	}

	repositories := make(map[string]string)
	for name, app := range config.Apps {
		if !namePattern.MatchString(name) || name == "app-runtime" {
			return manifest{}, fmt.Errorf("invalid app name %q", name)
		}
		ref, err := reference.ParseNormalizedNamed(app.Image)
		if err != nil {
			return manifest{}, fmt.Errorf("app %q: invalid image %q: %w", name, app.Image, err)
		}
		app.Image = reference.TagNameOnly(ref).String()
		app.ID = imageID(ref)
		if other, exists := repositories[app.ID]; exists && other != ref.Name() {
			return manifest{}, fmt.Errorf("images %q and %q generate the same app ID %q", other, ref.Name(), app.ID)
		}
		repositories[app.ID] = ref.Name()
		if err := app.validateMounts(); err != nil {
			return manifest{}, fmt.Errorf("app %q: %w", name, err)
		}
		config.Apps[name] = app
	}
	return config, nil
}

func imageID(ref reference.Named) string {
	host := strings.ToLower(reference.Domain(ref))
	var port string
	if hostname, p, err := net.SplitHostPort(host); err == nil {
		host, port = hostname, p
	}
	var registry string
	if strings.HasPrefix(host, "[") {
		registry = "ipv6-" + strings.ReplaceAll(strings.Trim(host, "[]"), ":", "-")
	} else {
		labels := strings.Split(host, ".")
		slices.Reverse(labels)
		registry = strings.Join(labels, ".")
	}
	if port != "" {
		registry += "-" + port
	}
	return registry + "." + strings.ReplaceAll(reference.Path(ref), "/", ".")
}

func (app *appSpec) validateMounts() error {
	targets := make(map[string]bool)
	addTarget := func(target string) error {
		clean := path.Clean(target)
		if !path.IsAbs(target) || clean == "/" {
			return fmt.Errorf("mount target %q must be an absolute container path other than /", target)
		}
		if targets[clean] {
			return fmt.Errorf("duplicate mount target %q", target)
		}
		targets[clean] = true
		return nil
	}

	for _, bind := range app.Mounts {
		if bind.Source == "" {
			return errors.New("bind mount requires a source")
		}
		if err := addTarget(bind.Target); err != nil {
			return err
		}
	}
	for _, volume := range app.Volumes {
		if volume.Name != "" && !namePattern.MatchString(volume.Name) {
			return fmt.Errorf("invalid volume name %q", volume.Name)
		}
		if err := addTarget(volume.Target); err != nil {
			return err
		}
	}
	return nil
}

func (volume volumeSpec) dockerName(appID string) string {
	if volume.Name == "" {
		return appID
	}
	return appID + "." + volume.Name
}
