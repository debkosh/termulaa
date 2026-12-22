package main

// The browser's profiles: a folder each in ~/.termulaa/browser, with Chrome's
// own data and what is said of it to who looks for one to use.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// sharedProfile is the one an agent has unless it names another. It is always there.
const sharedProfile = "shared"

var (
	errNoProfile = errors.New("no such profile")
	profileName  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
)

type browserProfile struct {
	For     string            `json:"for"`
	SignIns map[string]string `json:"sign_ins,omitempty"` // by site, the day the person last said so
}

func profileDir(name string) string { return filepath.Join(termulaaHome(), "browser", name) }

func aboutProfile(name string) string { return filepath.Join(profileDir(name), "about.json") }

func profileExists(name string) error {
	if name == sharedProfile {
		return nil
	}
	if profileName.MatchString(name) {
		if _, err := os.Stat(aboutProfile(name)); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%w: %q. See termulaa browser profiles", errNoProfile, name)
}

func loadProfile(name string) (p browserProfile, err error) {
	data, err := os.ReadFile(aboutProfile(name))
	if err == nil {
		err = json.Unmarshal(data, &p)
	} else if name == sharedProfile && errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if name == sharedProfile {
		p.For = "what every agent uses unless it names another"
	}
	return p, err
}

func createProfile(name, what string) error {
	if !profileName.MatchString(name) {
		return errors.New("a profile's name is lowercase letters, digits and dashes, 32 at most")
	}
	if name == sharedProfile {
		return errors.New("that one is always there")
	}
	if err := os.MkdirAll(profileDir(name), 0o700); err != nil {
		return err
	}
	data, _ := json.Marshal(browserProfile{For: what})
	f, err := os.OpenFile(aboutProfile(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("there is a profile %q already", name)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// noteSignIn keeps that the person signed in there, for profiles to say. Call
// with browserMu held.
func noteSignIn(name, site string) error {
	p, err := loadProfile(name)
	if err != nil {
		return err
	}
	if p.SignIns == nil {
		p.SignIns = map[string]string{}
	}
	p.SignIns[site] = time.Now().Format(time.DateOnly)
	data, _ := json.Marshal(p)
	next := aboutProfile(name) + ".new"
	if err := os.WriteFile(next, data, 0o600); err != nil {
		return err
	}
	return os.Rename(next, aboutProfile(name))
}

func listProfiles(stdout, stderr io.Writer) int {
	names := []string{sharedProfile}
	found, _ := filepath.Glob(aboutProfile("*"))
	for _, path := range found {
		if name := filepath.Base(filepath.Dir(path)); name != sharedProfile {
			names = append(names, name)
		}
	}
	for _, name := range names {
		p, err := loadProfile(name)
		if err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintf(stdout, "%s: %s\n", name, p.For)
		var sites []string
		for _, site := range slices.Sorted(maps.Keys(p.SignIns)) {
			sites = append(sites, site+" ("+p.SignIns[site]+")")
		}
		if len(sites) > 0 {
			fmt.Fprintf(stdout, "  signed in to %s\n", strings.Join(sites, ", "))
		}
	}
	return 0
}
