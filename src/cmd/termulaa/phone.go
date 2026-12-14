package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strings"
)

var (
	androidPackage = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	logName        = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
)

// runPhone asks the termulaa app, through its socket (TERMULAA_APP_SOCKET), for
// what only an app can reach, such as another app's shared logs.
func runPhone(args []string, stdout, stderr io.Writer) int {
	var uri string
	switch {
	case len(args) == 2 && args[0] == "read" && strings.HasPrefix(args[1], "content://"):
		uri = args[1]
	case (len(args) == 2 || len(args) == 3) && args[0] == "logs" && androidPackage.MatchString(args[1]):
		name := "list"
		if len(args) == 3 {
			name = args[2]
		}
		if !logName.MatchString(name) {
			fmt.Fprint(stderr, helpPhone)
			return exitUsage
		}
		uri = "content://" + args[1] + ".logs/" + name
	default:
		fmt.Fprint(stderr, helpPhone)
		return exitUsage
	}
	sock := os.Getenv("TERMULAA_APP_SOCKET")
	if sock == "" {
		fmt.Fprintln(stderr, "termulaa phone: TERMULAA_APP_SOCKET is not set; phone runs on a phone paired through the termulaa app")
		return 1
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		fmt.Fprintf(stderr, "termulaa phone: the app is not answering: %v\n", err)
		return exitTransport
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "read %s\n", uri); err != nil {
		fmt.Fprintf(stderr, "termulaa phone: %v\n", err)
		return exitTransport
	}
	r := bufio.NewReader(conn)
	status, err := r.ReadString('\n')
	if err != nil {
		fmt.Fprintf(stderr, "termulaa phone: the app closed without an answer: %v\n", err)
		return exitTransport
	}
	status = strings.TrimSuffix(status, "\n")
	if status != "ok" {
		fmt.Fprintf(stderr, "termulaa phone: %s\n", strings.TrimPrefix(status, "error "))
		return 1
	}
	if _, err := io.Copy(stdout, r); err != nil {
		fmt.Fprintf(stderr, "termulaa phone: %v\n", err)
		return exitTransport
	}
	return 0
}
