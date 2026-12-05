package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExtractFileFromImageNeverStartsContainer(t *testing.T) {
	const content = "synthetic image file\n"
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	if err := writer.WriteHeader(&tar.Header{Name: "descriptor.json", Mode: 0o644, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	var creates, removes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(req.URL.Path, "/_ping"):
			w.Header().Set("API-Version", "1.44")
			w.WriteHeader(http.StatusOK)
		case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/containers/create"):
			creates.Add(1)
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"Id":"scratch"}`)
		case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/containers/scratch/archive"):
			if req.URL.Query().Get("path") != "/descriptor.json" {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"message":"Could not find the file"}`)
				return
			}
			w.Header().Set("X-Docker-Container-Path-Stat", "e30=")
			_, _ = w.Write(archive.Bytes())
		case req.Method == http.MethodDelete && strings.HasSuffix(req.URL.Path, "/containers/scratch"):
			removes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Docker request: %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	host, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_HOST", "tcp://"+host.Host)
	t.Setenv("DOCKER_TLS_VERIFY", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_API_VERSION", "1.44")

	backend := Backend{}
	got, err := backend.ExtractFileFromImage(context.Background(), "test:fixture", "/descriptor.json")
	if err != nil || string(got) != content {
		t.Fatalf("descriptor extraction got %q, %v", got, err)
	}
	_, err = backend.ExtractFileFromImage(context.Background(), "test:fixture", "/missing.json")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing descriptor error = %v", err)
	}
	_, err = ExtractServiceSkill(context.Background(), "test:fixture", "/missing.md")
	if err == nil || !strings.Contains(err.Error(), "Could not find the file") {
		t.Fatalf("missing skill error changed: %v", err)
	}
	if creates.Load() != 3 || removes.Load() != 3 {
		t.Fatalf("temporary containers created=%d removed=%d", creates.Load(), removes.Load())
	}
}
