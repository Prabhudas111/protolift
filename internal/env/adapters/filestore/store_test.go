// Copyright 2026 Prabhudas Avanigadda (Proto.Engineer)
// SPDX-License-Identifier: Apache-2.0

package filestore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Prabhudas111/protolift/internal/env/domain"
	"github.com/Prabhudas111/protolift/internal/env/ports"
	"github.com/Prabhudas111/protolift/internal/shared/errs"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadProjectComposeAndHints(t *testing.T) {
	proj := t.TempDir()
	write(t, filepath.Join(proj, "compose.yaml"), `
services:
  db: {image: "postgres:16"}
  web:
    build: {context: ./web, dockerfile: Dockerfile.dev}
`)
	write(t, filepath.Join(proj, "web", "Dockerfile.dev"), "FROM --platform=$BUILDPLATFORM node:22 AS deps\nFROM deps\nFROM nginx:1.27\n")
	s := &Store{Root: t.TempDir()}
	p, err := s.LoadProject(context.Background(), proj, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Folders) != 1 || p.Folders[0].Compose != "compose.yaml" || p.Folders[0].RemotePath == "" {
		t.Fatalf("folders = %+v", p.Folders)
	}
	h, err := s.Hints(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Images) != 1 || h.Images[0] != "postgres:16" || h.Services != 2 {
		t.Fatalf("hints = %+v", h)
	}
	if len(h.BaseImages) != 2 || h.BaseImages[0] != "nginx:1.27" || h.BaseImages[1] != "node:22" {
		t.Fatalf("base images = %+v (stage name must be skipped)", h.BaseImages)
	}
}

func TestSettingsMultiFolderAndMistakes(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	api := filepath.Join(root, "api")
	write(t, filepath.Join(app, "package.json"), "{}")
	write(t, filepath.Join(api, "go.mod"), "module x")
	s := &Store{Root: t.TempDir()}
	path, _, err := s.EditSettings(app, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, "idle_minutes = 45\n[[folder]]\npath = \".\"\nrun = \"npm run dev\"\nports = [3000]\n[[folder]]\npath = \"../api\"\nrun = \"make dev\"\nports = [8080]\n")
	p, err := s.LoadProject(context.Background(), app, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Folders) != 2 || p.Folders[1].RemotePath != "/work/api" || p.Settings.IdleMinutes != 45 {
		t.Fatalf("project = %+v", p)
	}
	write(t, path, "size = \"HUGE\"\n")
	if _, err := s.LoadProject(context.Background(), app, ""); errs.CodeOf(err) != errs.CodeInvalidInput {
		t.Fatalf("bad size must be INVALID_INPUT, got %v", err)
	}
	write(t, path, "[[folder]]\npath = \"../missing\"\n")
	if _, err := s.LoadProject(context.Background(), app, ""); errs.CodeOf(err) != errs.CodeInvalidInput {
		t.Fatalf("missing folder must be INVALID_INPUT, got %v", err)
	}
}

func TestConfigSetsValuesAndNamedEnvsStartFromTheFolder(t *testing.T) {
	app := t.TempDir()
	s := &Store{Root: t.TempDir()}
	ctx := context.Background()

	// A new file is short: only the folder.
	_, text, err := s.EditSettings(app, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "idle_minutes =") || !strings.Contains(text, "[[folder]]") {
		t.Fatalf("new settings file should hold only the folder:\n%s", text)
	}

	// key=value sets settings and the first folder, no hand editing.
	_, text, err = s.EditSettings(app, "", map[string]string{"size": "xl", "run": "make dev", "ports": "3000,8080", "idle_minutes": "45"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.LoadProject(ctx, app, "")
	if err != nil {
		t.Fatal(err)
	}
	f := p.Folders[0]
	if p.Settings.Size != "XL" || p.Settings.IdleMinutes != 45 || f.Run != "make dev" || len(f.Ports) != 2 || f.Ports[1] != 8080 {
		t.Fatalf("project = %+v\n%s", p, text)
	}
	if strings.Contains(text, "cloud =") || strings.Contains(text, "arch =") || strings.Contains(text, "max_hours =") || strings.Contains(text, "budget_usd =") {
		t.Fatalf("unset values must not be written:\n%s", text)
	}

	// A named env with no file of its own reads the folder's settings.
	named, err := s.LoadProject(ctx, app, "agent1")
	if err != nil {
		t.Fatal(err)
	}
	if named.Settings.Size != "XL" || named.Folders[0].Run != "make dev" {
		t.Fatalf("named env did not start from the folder's settings: %+v", named)
	}
	// Only looking shows the folder's file and makes no copy, so later
	// folder changes still reach the named env.
	folderPath, _, _ := s.EditSettings(app, "", nil)
	if p, _, err := s.EditSettings(app, "agent1", nil); err != nil || p != folderPath {
		t.Fatalf("looking at a named env should show %s, got %s (%v)", folderPath, p, err)
	}
	// Changing it copies the folder's file first, and leaves the folder alone.
	if _, _, err := s.EditSettings(app, "agent1", map[string]string{"size": "M"}); err != nil {
		t.Fatal(err)
	}
	named, _ = s.LoadProject(ctx, app, "agent1")
	folder, _ := s.LoadProject(ctx, app, "")
	if named.Settings.Size != "M" || named.Folders[0].Run != "make dev" || folder.Settings.Size != "XL" {
		t.Fatalf("named = %+v, folder = %+v", named.Settings, folder.Settings)
	}

	// Bad values and unknown keys are refused, and nothing is written.
	for _, bad := range []map[string]string{{"size": "HUGE"}, {"ports": "web"}, {"ports": "70000"}, {"idle": "5"}, {"max_hours": "999"}} {
		if _, _, err := s.EditSettings(app, "", bad); errs.CodeOf(err) != errs.CodeInvalidInput {
			t.Fatalf("%v must be INVALID_INPUT, got %v", bad, err)
		}
	}
	if folder, _ := s.LoadProject(ctx, app, ""); folder.Settings.Size != "XL" {
		t.Fatalf("a refused change was written: %+v", folder.Settings)
	}

	// Budgets go through the same file and keep the folders.
	if err := s.UpdateSettings(app, "", func(st *domain.Settings) { st.Budget.DailyUSD = 5 }); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.LoadProject(ctx, app, ""); p.Settings.Budget.DailyUSD != 5 || p.Folders[0].Run != "make dev" {
		t.Fatalf("budget change lost settings: %+v", p)
	}
}

func TestEnvFilesSkipExamples(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".env"), "A=1")
	write(t, filepath.Join(dir, ".env.local"), "B=2")
	write(t, filepath.Join(dir, ".env.example"), "A=")
	write(t, filepath.Join(dir, "sub", ".env"), "C=3")
	s := &Store{Root: t.TempDir()}
	files, err := s.EnvFiles(domainFolder(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || string(files[".env"]) != "A=1" {
		t.Fatalf("files = %v", files)
	}
}

func TestEnvRecordRoundTrip(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	if _, ok, err := s.LoadEnv("abc"); ok || err != nil {
		t.Fatalf("missing record: ok=%v err=%v", ok, err)
	}
	r := ports.EnvRecord{ID: "abc", Name: "app", Ports: []int{8080, 3000}}
	if err := s.SaveEnv(r); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LoadEnv("abc")
	if err != nil || !ok || got.Ports[0] != 3000 {
		t.Fatalf("got %+v %v %v", got, ok, err)
	}
	if err := s.RemoveEnv("abc"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.LoadEnv("abc"); ok {
		t.Fatal("record must be gone")
	}
}

func domainFolder(dir string) domain.Folder { return domain.Folder{LocalPath: dir} }
