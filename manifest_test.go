package main

import (
	"strings"
	"testing"
)

func TestImageBasedVolumeNames(t *testing.T) {
	config, err := parseManifest(strings.NewReader(`
apps:
  gallery-dl:
    image: ghcr.io/mikf/gallery-dl:latest
    volumes:
      - target: /config
      - name: cache
        target: /cache
  gallery-next:
    image: ghcr.io/mikf/gallery-dl@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  alpine:
    image: alpine
  private:
    image: registry.example.com:5000/team/tool:v2
`))
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"gallery-dl":   "io.ghcr.mikf.gallery-dl",
		"gallery-next": "io.ghcr.mikf.gallery-dl",
		"alpine":       "io.docker.library.alpine",
		"private":      "com.example.registry-5000.team.tool",
	} {
		if got := config.Apps[name].ID; got != want {
			t.Errorf("%s ID = %q, want %q", name, got, want)
		}
	}
	app := config.Apps["gallery-dl"]
	if got := app.Volumes[0].dockerName(app.ID); got != app.ID {
		t.Errorf("default volume name = %q, want %q", got, app.ID)
	}
	if got := app.Volumes[1].dockerName(app.ID); got != app.ID+".cache" {
		t.Errorf("named volume = %q, want %q", got, app.ID+".cache")
	}
}

func TestRejectDuplicateMountTargets(t *testing.T) {
	_, err := parseManifest(strings.NewReader(`
apps:
  tool:
    image: alpine
    mounts:
      - source: ~/data
        target: /data/
    volumes:
      - target: /data
`))
	if err == nil || !strings.Contains(err.Error(), "duplicate mount target") {
		t.Fatalf("expected duplicate mount error, got %v", err)
	}
}
