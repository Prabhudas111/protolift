// Copyright 2026 Prabhudas Avanigadda (Proto.Engineer)
// SPDX-License-Identifier: Apache-2.0

package filestore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Prabhudas111/protolift/internal/env/domain"
	"github.com/Prabhudas111/protolift/internal/shared/errs"
)

// settingsFile is the TOML shape of a project's settings. Empty values are
// left out, so the file only holds what the user chose.
type settingsFile struct {
	Cloud       string        `toml:"cloud,omitempty"`
	Size        string        `toml:"size,omitempty"`
	Arch        string        `toml:"arch,omitempty"`
	IdleMinutes int           `toml:"idle_minutes,omitzero"`
	MaxHours    int           `toml:"max_hours,omitzero"`
	DailyUSD    float64       `toml:"daily_budget_usd,omitzero"`
	MonthlyUSD  float64       `toml:"monthly_budget_usd,omitzero"`
	Folders     []folderEntry `toml:"folder"`
}

type folderEntry struct {
	Path  string `toml:"path"`
	Setup string `toml:"setup,omitempty"`
	Run   string `toml:"run,omitempty"`
	Ports []int  `toml:"ports,omitempty"`
}

// settingKeys are the names `protolift config key=value` accepts. run, setup
// and ports belong to the first folder.
var settingKeys = []string{"cloud", "size", "arch", "idle_minutes", "max_hours",
	"daily_budget_usd", "monthly_budget_usd", "run", "setup", "ports"}

func (sf settingsFile) settings() domain.Settings {
	return domain.Settings{Cloud: strings.ToLower(sf.Cloud), Size: sf.Size, Arch: domain.Arch(strings.ToLower(sf.Arch)),
		IdleMinutes: sf.IdleMinutes, MaxHours: sf.MaxHours,
		Budget: domain.Budget{DailyUSD: sf.DailyUSD, MonthlyUSD: sf.MonthlyUSD}}
}

// sourceOf is the file a project's settings are read from. A named env
// with no file of its own uses its folder's file, so `--name` runs start
// from the settings the user already made.
func sourceOf(abs, name, path string) string {
	if name == "" {
		return path
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return filepath.Join(filepath.Dir(path), domain.ProjectID(abs, "")+".toml")
	}
	return path
}

// readSettings decodes the settings of the project. A missing file is no
// settings, not an error.
func readSettings(from string) (settingsFile, error) {
	var sf settingsFile
	if _, err := toml.DecodeFile(from, &sf); err != nil && !errors.Is(err, os.ErrNotExist) {
		return sf, errs.Wrap(errs.CodeInvalidInput, err, "your settings file has a mistake",
			"fix "+from+" (run `protolift config` to see its path)")
	}
	return sf, nil
}

// ensureSettings creates the project's settings file if it is missing: a
// copy of the folder's file for a named env, or the short template.
func (s *Store) ensureSettings(dir, name string) (abs, path string, err error) {
	abs, _, _, path, err = s.identity(dir, name)
	if err != nil {
		return "", "", err
	}
	if _, err := os.Stat(path); err == nil {
		return abs, path, nil
	}
	body := []byte(template(abs))
	if from := sourceOf(abs, name, path); from != path {
		if b, err := os.ReadFile(from); err == nil {
			body = b
		}
	}
	return abs, path, writeAtomic(path, body)
}

// EditSettings creates the settings file if missing, applies each
// key=value in set, and returns the file's path and text. With nothing to
// set it never parses the file, so a file with a mistake can still be found,
// and a named env without its own file shows the folder's file it reads.
func (s *Store) EditSettings(dir, name string, set map[string]string) (string, string, error) {
	if len(set) == 0 && name != "" {
		abs, _, _, path, err := s.identity(dir, name)
		if err != nil {
			return "", "", err
		}
		if sourceOf(abs, name, path) != path {
			name = ""
		}
	}
	abs, path, err := s.ensureSettings(dir, name)
	if err != nil {
		return "", "", err
	}
	if len(set) > 0 {
		sf, err := readSettings(path)
		if err != nil {
			return "", "", err
		}
		keys := make([]string, 0, len(set))
		for k := range set {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := applySetting(&sf, strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(set[k])); err != nil {
				return "", "", err
			}
		}
		if err := saveSettings(path, abs, sf); err != nil {
			return "", "", err
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", errs.Wrap(errs.CodeInternal, err, "cannot read "+path, "")
	}
	return path, string(b), nil
}

// UpdateSettings changes a project's settings and keeps its folders.
func (s *Store) UpdateSettings(dir, name string, change func(*domain.Settings)) error {
	abs, path, err := s.ensureSettings(dir, name)
	if err != nil {
		return err
	}
	sf, err := readSettings(path)
	if err != nil {
		return err
	}
	st := sf.settings()
	change(&st)
	sf.Cloud, sf.Size, sf.Arch, sf.IdleMinutes, sf.MaxHours = st.Cloud, st.Size, string(st.Arch), st.IdleMinutes, st.MaxHours
	sf.DailyUSD, sf.MonthlyUSD = st.Budget.DailyUSD, st.Budget.MonthlyUSD
	return saveSettings(path, abs, sf)
}

// saveSettings checks every value, then writes the file atomically.
func saveSettings(path, abs string, sf settingsFile) error {
	if _, err := sf.settings().Normalize(); err != nil {
		return err
	}
	if len(sf.Folders) == 0 {
		sf.Folders = []folderEntry{{Path: "."}}
	}
	for _, f := range sf.Folders {
		for _, p := range f.Ports {
			if err := domain.ValidPort(p); err != nil {
				return err
			}
		}
	}
	var buf bytes.Buffer
	buf.WriteString(header(abs) + "\n")
	enc := toml.NewEncoder(&buf)
	enc.Indent = ""
	if err := enc.Encode(sf); err != nil {
		return errs.Wrap(errs.CodeInternal, err, "cannot encode the settings", "")
	}
	return writeAtomic(path, buf.Bytes())
}

// applySetting sets one key. An empty value goes back to the default.
func applySetting(sf *settingsFile, key, val string) error {
	if len(sf.Folders) == 0 {
		sf.Folders = []folderEntry{{Path: "."}}
	}
	first := &sf.Folders[0]
	switch key {
	case "cloud":
		sf.Cloud = strings.ToLower(val)
	case "size":
		sf.Size = strings.ToUpper(val)
	case "arch":
		sf.Arch = strings.ToLower(val)
	case "idle_minutes":
		return parseInt(key, val, &sf.IdleMinutes)
	case "max_hours":
		return parseInt(key, val, &sf.MaxHours)
	case "daily_budget_usd":
		return parseUSD(key, val, &sf.DailyUSD)
	case "monthly_budget_usd":
		return parseUSD(key, val, &sf.MonthlyUSD)
	case "run":
		first.Run = val
	case "setup":
		first.Setup = val
	case "ports":
		first.Ports = nil
		for _, f := range strings.FieldsFunc(strings.Trim(val, "[]"), func(r rune) bool { return r == ',' || r == ' ' }) {
			p, err := strconv.Atoi(f)
			if err != nil {
				return errs.New(errs.CodeInvalidInput, fmt.Sprintf("ports %q is not a list of numbers", val), "for example: ports=3000 or ports=3000,8080")
			}
			first.Ports = append(first.Ports, p)
		}
	default:
		return errs.New(errs.CodeInvalidInput, fmt.Sprintf("%q is not a setting", key), "use one of: "+strings.Join(settingKeys, ", "))
	}
	return nil
}

func parseInt(key, val string, out *int) error {
	if val == "" {
		*out = 0
		return nil
	}
	n, err := strconv.Atoi(val)
	if err != nil {
		return errs.New(errs.CodeInvalidInput, fmt.Sprintf("%s %q is not a whole number", key, val), "for example: "+key+"=60")
	}
	*out = n
	return nil
}

func parseUSD(key, val string, out *float64) error {
	if val == "" {
		*out = 0
		return nil
	}
	n, err := strconv.ParseFloat(strings.TrimPrefix(val, "$"), 64)
	if err != nil {
		return errs.New(errs.CodeInvalidInput, fmt.Sprintf("%s %q is not an amount", key, val), "for example: "+key+"=5")
	}
	*out = n
	return nil
}

func header(dir string) string {
	return fmt.Sprintf(`# protolift settings for %s
# Kept outside your project. Change a value with: protolift config size=M
# Keys: %s.
# run, setup and ports belong to the first folder. Add more [[folder]] blocks by hand.
`, dir, strings.Join(settingKeys, ", "))
}

// template is a new project's file: only the folder, every other value
// uses its default until the user sets it.
func template(dir string) string {
	return header(dir) + `
[[folder]]
path = "."
`
}
