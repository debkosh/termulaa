package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestBrowserProfiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	run := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := runBrowser(args, &out, &errs)
		return code, out.String(), errs.String()
	}
	const shared = "shared: what every agent uses unless it names another\n"
	if _, out, _ := run("profiles"); out != shared {
		t.Fatalf("at first there is %q", out)
	}
	if code, _, _ := run("-profile", "work", "connect"); code == 0 {
		t.Fatal("connected to a profile nobody made")
	}
	if code, _, errs := run("create", "work", "the", "second", "account"); code != 0 {
		t.Fatal(errs)
	}
	for _, name := range []string{"work", "shared", "Work", "../work", "", "a/b", "-x"} {
		if code, _, _ := run("create", name, "x"); code == 0 {
			t.Errorf("made %q", name)
		}
	}
	if _, out, _ := run("-profile", "work", "connect"); !strings.Contains(out, "profile=work") {
		t.Fatalf("connects to %q", out)
	}
	for _, name := range []string{"work", sharedProfile} {
		if name == sharedProfile { // Chrome makes its folder when it first starts
			if err := os.MkdirAll(profileDir(name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		for _, site := range []string{"portal.test", "mail.test", "portal.test"} {
			if err := noteSignIn(name, site); err != nil {
				t.Fatal(err)
			}
		}
	}
	day := time.Now().Format(time.DateOnly)
	signedIn := "  signed in to mail.test (" + day + "), portal.test (" + day + ")\n"
	if _, out, _ := run("profiles"); out != shared+signedIn+"work: the second account\n"+signedIn {
		t.Fatalf("then there is %q", out)
	}
}
