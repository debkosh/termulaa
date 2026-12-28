package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// runBrowser is an agent's way to the browser (docs/browser.md).
func runBrowser(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("browser", stderr)
	as := fs.String("as", cmp.Or(claudeSession(), "shell"), "")
	profile := fs.String("profile", sharedProfile, "")
	if code, done := parse(fs, args); done {
		return code
	}
	folder := claudeFolder()
	if folder == "" {
		folder, _ = os.Getwd()
	}
	name := defaultFrom(folder)
	host := fmt.Sprintf("127.0.0.1:%d", loadFullConfig().Port)
	rest := fs.Args()
	if len(rest) == 1 && rest[0] == "profiles" {
		return listProfiles(stdout, stderr)
	}
	if len(rest) >= 3 && rest[0] == "create" {
		if err := createProfile(rest[1], strings.Join(rest[2:], " ")); err != nil {
			return fail(stderr, err)
		}
		fmt.Fprintf(stdout, "Made. Use it with -profile %s\n", rest[1])
		return 0
	}
	if err := profileExists(*profile); err != nil {
		return fail(stderr, err)
	}
	switch {
	case len(rest) == 1 && rest[0] == "connect":
		fmt.Fprintf(stdout, "ws://%s/ws/browser/agent?%s\n", host, url.Values{"as": {*as}, "name": {name}, "profile": {*profile}}.Encode())
		return 0
	case len(rest) >= 2 && rest[0] == "login":
		ok, at, err := browserLogin(host, rest[1], strings.Join(rest[2:], " "), *as, name, *profile, stderr)
		if err != nil {
			return fail(stderr, err)
		}
		if !ok {
			fmt.Fprintln(stdout, "The page was closed.")
			return 1
		}
		fmt.Fprintln(stdout, "They gave it back. The page is at", at)
		return 0
	}
	fmt.Fprint(stderr, helpFor("browser"))
	return exitUsage
}

// browserLink is the browser's page on the server this machine is paired with,
// which knows a machine by its token's hash. "" when it is not paired.
func browserLink() string {
	st := loadRCState()
	if st.Token == "" {
		return ""
	}
	return fmt.Sprintf("%s/rc/t/%x/browser", strings.TrimRight(st.Server, "/"), sha256.Sum256([]byte(st.Token)))
}

func browserLogin(host, address, why, as, name, profile string, stderr io.Writer) (ok bool, at string, err error) {
	address, err = webAddress(address)
	if err != nil {
		return false, "", err
	}
	u, _ := url.Parse(address)
	where := "the browser."
	if profile != sharedProfile {
		where = "the browser's " + profile + " profile."
	}
	m := notifyMessage{V: 1, Level: "decision", From: name, Key: as, Link: browserLink(),
		Title: clipRunes("Please sign in to "+u.Hostname()+" in "+where, notifyTitleMax), Body: clipBytes(why, notifyBodyMax)}
	reply := byLink
	if m.Link == "" {
		reply = byNone
	}
	err = m.answerBy(reply)
	if _, told := m.tellAgents(why, false, ""); err == nil {
		err = told
	}
	if err != nil {
		fmt.Fprintln(stderr, "termulaa:", err) // the phone is told all the same
	}
	defer func() { _ = settleAgent(as) }()
	if err := sendNotify(m); err != nil {
		fmt.Fprintln(stderr, "termulaa: no phone was told:", err)
	} else {
		defer func() { _ = sendNotify(notifyMessage{V: 1, Cancel: m.Key}) }()
	}
	body, _ := json.Marshal(map[string]string{"url": address, "why": why, "as": as, "name": name, "profile": profile})
	res, err := http.Post("http://"+host+"/api/browser/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return false, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return false, "", errors.New(strings.TrimSpace(string(text)))
	}
	var r struct {
		OK  bool
		URL string
	}
	err = json.NewDecoder(res.Body).Decode(&r)
	return r.OK, r.URL, err
}
