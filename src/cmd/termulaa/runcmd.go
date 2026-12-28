package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// runRun is an agent's way to a command that asks for the person's password.
func runRun(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("run", stderr)
	if code, done := parse(fs, args); done {
		return code
	}
	if fs.NArg() < 2 {
		fmt.Fprint(stderr, helpFor("run"))
		return exitUsage
	}
	command, why := fs.Arg(0), strings.Join(fs.Args()[1:], " ")
	folder, err := os.Getwd()
	if err != nil {
		return fail(stderr, err)
	}
	name := defaultFrom(folder)
	base := fmt.Sprintf("http://127.0.0.1:%d", loadFullConfig().Port)
	var asked struct{ ID string }
	if err := runCall(base+"/api/run", map[string]any{"name": name, "command": command, "why": why, "folder": folder, "env": os.Environ()}, &asked); err != nil {
		return fail(stderr, err)
	}
	var res struct {
		State  string
		Code   int
		Output []byte
	}
	waited := make(chan error, 1) // before they are told: it starts only for one who waits
	go func() { waited <- runCall(base+"/api/run/"+asked.ID+"/wait", nil, &res) }()
	page := base + "/run/" + asked.ID
	link := strings.TrimSuffix(browserLink(), "/browser")
	if link != "" {
		link += "/run/" + asked.ID
	}
	m := notifyMessage{V: 1, Level: "decision", From: name, Key: "run-" + asked.ID, Link: link,
		Title: clipRunes("Please type your password for a command I need to run.", notifyTitleMax), Body: clipBytes(why, notifyBodyMax)}
	reply := byLink
	if link == "" {
		reply = byNone
	}
	err = m.answerBy(reply)
	if _, told := m.tellAgents(why, false, ""); err == nil {
		err = told
	}
	if err != nil {
		fmt.Fprintln(stderr, "termulaa:", err)
	}
	defer func() { _ = settleAgent(m.Key) }()
	if err := sendNotify(m); err != nil {
		fmt.Fprintln(stderr, "termulaa: no phone was told:", err)
	} else {
		defer func() { _ = sendNotify(notifyMessage{V: 1, Cancel: m.Key}) }()
	}
	fmt.Fprintln(stderr, "Waiting for them at", page)
	if err := <-waited; err != nil {
		return fail(stderr, err)
	}
	if res.State != "ended" {
		return fail(stderr, errors.New("they said not now, and it was not run"))
	}
	_, _ = stdout.Write(res.Output)
	return res.Code
}

func runCall(url string, in, out any) error {
	body, _ := json.Marshal(in)
	res, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return errors.New(strings.TrimSpace(string(text)))
	}
	return json.NewDecoder(res.Body).Decode(out)
}
