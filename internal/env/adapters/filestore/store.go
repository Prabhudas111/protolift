// Copyright 2026 Prabhudas Avanigadda (Proto.Engineer)
// SPDX-License-Identifier: Apache-2.0

// Package filestore implements ports.Store with files under ~/.protolift.
// It reads the user's project but never writes into it.
package filestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Prabhudas111/protolift/internal/env/domain"
	"github.com/Prabhudas111/protolift/internal/env/ports"
	"github.com/Prabhudas111/protolift/internal/shared/errs"
)

// composeFiles are the names Docker Compose itself looks for, in its order.
var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

// maxEnvFile stops a huge file named .env from being read into memory.
const maxEnvFile = 1 << 20

// Store keeps protolift's files under Root.
type Store struct{ Root string }

var _ ports.Store = (*Store)(nil)

// New uses $PROTOLIFT_HOME, or ~/.protolift.
func New() (*Store, error) {
	if v := os.Getenv("PROTOLIFT_HOME"); v != "" {
		return &Store{Root: v}, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, err, "cannot find your home folder", "set PROTOLIFT_HOME to a folder protolift may use")
	}
	return &Store{Root: filepath.Join(h, ".protolift")}, nil
}

// Dir returns a sub folder of Root, created owner-only.
func (s *Store) Dir(parts ...string) (string, error) {
	p := filepath.Join(append([]string{s.Root}, parts...)...)
	if err := os.MkdirAll(p, 0o700); err != nil {
		return "", errs.Wrap(errs.CodeInternal, err, "cannot create "+p, "check the permissions of "+s.Root)
	}
	return p, nil
}

func (s *Store) identity(dir, name string) (abs, id, pname, settings string, err error) {
	abs, err = filepath.Abs(dir)
	if err != nil {
		return "", "", "", "", errs.Wrap(errs.CodeInvalidInput, err, "cannot resolve the folder "+dir, "")
	}
	if st, e := os.Stat(abs); e != nil || !st.IsDir() {
		return "", "", "", "", errs.New(errs.CodeInvalidInput, abs+" is not a folder", "run protolift inside your project folder")
	}
	id = domain.ProjectID(abs, name)
	pd, err := s.Dir("projects")
	if err != nil {
		return "", "", "", "", err
	}
	return abs, id, domain.ProjectName(filepath.Base(abs), name), filepath.Join(pd, id+".toml"), nil
}

// LoadProject reads the folder and its optional settings file.
func (s *Store) LoadProject(_ context.Context, dir, name string) (domain.Project, error) {
	abs, id, pname, settingsPath, err := s.identity(dir, name)
	if err != nil {
		return domain.Project{}, err
	}
	settingsPath = sourceOf(abs, name, settingsPath)
	sf, err := readSettings(settingsPath)
	if err != nil {
		return domain.Project{}, err
	}
	settings, err := sf.settings().Normalize()
	if err != nil {
		return domain.Project{}, err
	}
	p := domain.Project{ID: id, Name: pname, Dir: abs, Settings: settings, SettingsPath: settingsPath}
	if len(sf.Folders) == 0 {
		sf.Folders = []folderEntry{{Path: "."}}
	}
	locals := make([]string, len(sf.Folders))
	for i, f := range sf.Folders {
		lp := f.Path
		if lp == "" {
			lp = "."
		}
		if !filepath.IsAbs(lp) {
			lp = filepath.Join(abs, lp)
		}
		lp = filepath.Clean(lp)
		if st, err := os.Stat(lp); err != nil || !st.IsDir() {
			return domain.Project{}, errs.New(errs.CodeInvalidInput, fmt.Sprintf("folder %q in your settings does not exist", f.Path), "fix "+settingsPath)
		}
		locals[i] = lp
	}
	remotes := domain.RemotePaths(locals)
	for i, f := range sf.Folders {
		folder := domain.Folder{LocalPath: locals[i], RemotePath: remotes[i], Setup: f.Setup, Run: f.Run, Ports: f.Ports}
		if f.Run == "" {
			folder.Compose = findCompose(locals[i])
		}
		p.Folders = append(p.Folders, folder)
	}
	return p, nil
}

func findCompose(dir string) string {
	for _, c := range composeFiles {
		if st, err := os.Stat(filepath.Join(dir, c)); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// EnvFiles returns .env, .env.local, .env.development and similar files at
// the top of the folder. Example files are left out: they hold no secrets
// and are already in git.
func (s *Store) EnvFiles(f domain.Folder) (map[string][]byte, error) {
	entries, err := os.ReadDir(f.LocalPath)
	if err != nil {
		return nil, errs.Wrap(errs.CodeInternal, err, "cannot read "+f.LocalPath, "")
	}
	out := map[string][]byte{}
	for _, e := range entries {
		n := e.Name()
		if !e.Type().IsRegular() || (n != ".env" && !strings.HasPrefix(n, ".env.")) {
			continue
		}
		if strings.HasSuffix(n, ".example") || strings.HasSuffix(n, ".sample") || strings.HasSuffix(n, ".template") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, errs.Wrap(errs.CodeInternal, err, "cannot read "+n, "")
		}
		if info.Size() > maxEnvFile {
			return nil, errs.New(errs.CodeInvalidInput, n+" is larger than 1 MB", "env files should hold settings only. Use --no-env to skip them")
		}
		b, err := os.ReadFile(filepath.Join(f.LocalPath, n))
		if err != nil {
			return nil, errs.Wrap(errs.CodeInternal, err, "cannot read "+n, "")
		}
		out[n] = b
	}
	return out, nil
}

func envPath(s *Store, id string) (string, error) {
	d, err := s.Dir("envs")
	if err != nil {
		return "", err
	}
	return filepath.Join(d, id+".json"), nil
}

// LoadEnv returns the saved record, or ok=false when there is none.
func (s *Store) LoadEnv(id string) (ports.EnvRecord, bool, error) {
	p, err := envPath(s, id)
	if err != nil {
		return ports.EnvRecord{}, false, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return ports.EnvRecord{}, false, nil
	}
	if err != nil {
		return ports.EnvRecord{}, false, errs.Wrap(errs.CodeInternal, err, "cannot read "+p, "")
	}
	var r ports.EnvRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return ports.EnvRecord{}, false, errs.Wrap(errs.CodeInternal, err, p+" is damaged", "delete it. `protolift up` rebuilds it from AWS")
	}
	return r, true, nil
}

// SaveEnv writes atomically, so a crash never leaves half a file.
func (s *Store) SaveEnv(r ports.EnvRecord) error {
	p, err := envPath(s, r.ID)
	if err != nil {
		return err
	}
	sort.Ints(r.Ports)
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return errs.Wrap(errs.CodeInternal, err, "cannot encode state", "")
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return errs.Wrap(errs.CodeInternal, err, "cannot write "+tmp, "")
	}
	if err := os.Rename(tmp, p); err != nil {
		return errs.Wrap(errs.CodeInternal, err, "cannot save "+p, "")
	}
	return nil
}

// RemoveEnv deletes the record and the env's key files.
func (s *Store) RemoveEnv(id string) error {
	p, err := envPath(s, id)
	if err != nil {
		return err
	}
	kd, err := s.Dir("keys")
	if err != nil {
		return err
	}
	var all []error
	for _, f := range []string{p, filepath.Join(kd, id), filepath.Join(kd, id+".pub")} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			all = append(all, err)
		}
	}
	if err := errors.Join(all...); err != nil {
		return errs.Wrap(errs.CodeInternal, err, "cannot remove local files", "delete them by hand in "+s.Root)
	}
	return nil
}
