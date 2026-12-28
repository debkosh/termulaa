package main

import (
	"fmt"
	"io"
	"strings"
)

// usage is the top-level guide printed by `termulaa --help`, `termulaa
// help`, and bad arguments. The server's own flags follow it (flag.Usage).
const usage = `termulaa: your coding agents and terminals, from anywhere.

Server (the terminal in a browser tab, loopback-only):
  termulaa [-port N]               serve http://127.0.0.1:17380/
  termulaa -rc [flags]             run the remote-access agent (dials out to a rendezvous)
  termulaa update                  update this binary to the latest release
  termulaa -version                print the version

Client (reach a machine running the agent, from any terminal or script):
  termulaa pair -server <url> <code>   pair this device with a rendezvous (one-time code)
  termulaa machines [--json]           list the machines connected right now
  termulaa shell <machine>             interactive terminal on a machine
  termulaa exec <machine> -- <cmd>     run a command there, stream its output, exit with its code
  termulaa notify <level> "<title>"    tell the person on their phone and the web, or ask and wait
  termulaa browser login <url> <why>   have them sign in to a site, in the browser agents share
  termulaa run '<command>' '<why>'     have them run a command here that needs their password
  termulaa mcp                         the same for coding agents, as an MCP server
  termulaa speech setup                set up Whisper here for phone calls (model, vocabulary)
  termulaa pkg install <name>...       on a phone paired through the app: install Termux packages
  termulaa phone logs <package> [name] on a phone paired through the app: another app's shared logs
  termulaa help <command>              the full guide for one command
  termulaa help agents                 driving termulaa from an automation agent (no TTY)

Server and agent flags:
`

const helpBrowser = `usage: termulaa browser [-profile <name>] connect
       termulaa browser [-profile <name>] login <url> [<why>]
       termulaa browser profiles
       termulaa browser create <name> <what it is for>

A Chrome on this machine whose sign-ins are kept: a site the person signed in
to once stays signed in, for every agent that uses the same profile. They can
watch it, and take a tab over, on the machine's Browser page.

Without -profile it is the one named shared, which is right for most work.
Look at what there is before you ask for a sign-in: it may be there already.
Make another only to be apart from the rest, as for a second account on the
same site.

connect  print the address to drive it at, with Playwright:
           const b = await chromium.connectOverCDP(address)
           const page = await b.contexts()[0].newPage()
         You see only the tabs you opened, and find them again when you
         connect again. End with b.close(), which only disconnects; close the
         pages you are done with (page.close()).
login    ask the person to sign in at url, and wait until they say they have.
         It may take hours. Connect again after it: the page they signed in on
         is among yours. Never ask for a password, and never type one.

profiles list them: what each is for, and where the person has signed in.
create   make one. Any agent can use it.

While they hold a tab, what you do there waits until they give it back.

Exit codes:
  0    done
  1    they did not sign in
  2    bad arguments
  255  termulaa is not running here, or the browser did not start
`

const helpRun = `usage: termulaa run '<command>' '<why>'

Runs a command on this machine that needs the person's password, such as one with
sudo. They are told on their phone, see who asks, the command and why, start it
themselves, and type the password on its page. You wait, and carry on.

The command runs in this folder, under their login shell. It starts when they say
so, which may take hours. You get its exit code, and what it printed after the
last thing they typed. You never get the password: don't ask for one yourself, and
don't put one in the command.

Exit codes:
  the command's own once it has run
  2    bad arguments
  255  they said not now, or termulaa is not running here; stderr says which
`

const helpPkg = `usage: termulaa pkg install <name>...
       termulaa pkg remove <name>...
       termulaa pkg list
       termulaa pkg update

On a phone paired through the termulaa app (docs/phone-agent.md), installs
packages from Termux's repository, with their dependencies, into the app's
own prefix ($PREFIX). Each program then works by name in commands run there,
e.g. termulaa exec phone -- 'curl -s http://192.168.1.6/json/info'.
The shell there also has pkg as a short name for termulaa pkg.

update       fetch the package list again (otherwise it is kept a day)

Exit codes:
  0    done
  1    an unknown package, a bad download, or not on a paired phone
  2    bad arguments
  255  the package repository could not be reached
`

const helpPhone = `usage: termulaa phone logs <package> [<name>]
       termulaa phone read <content-uri>

On a phone paired through the termulaa app (docs/phone-agent.md), asks the
app for what only an app can reach. logs reads the logs another app shares
with termulaa, at content://<package>.logs/<name>; with no name it reads
list, which names the rest. The app must share them with termulaa's key
(docs/phone-agent.md, "Other apps' logs"). termulaa shares its own the same
way, e.g. termulaa exec phone -- 'termulaa phone logs com.debkosh.termulaa logcat'.

read reads any content URI the termulaa app is allowed to.

Exit codes:
  0    done
  1    the app refused (not installed, not shared with termulaa, no such
       log), or not on a paired phone
  2    bad arguments
  255  the termulaa app is not answering
`

const helpSpeech = `usage: termulaa speech setup
       termulaa speech transcribe <file.wav>

Whisper on this machine, for the phone app's "Whisper on the Mac"
recognition in session calls (docs/call.md). The phone records what you
say and posts it to this machine's agent (POST /api/transcribe), which
runs whisper.cpp and answers with the text.

setup        checks whisper.cpp (brew install whisper-cpp), writes the
             vocabulary file if it is missing, and downloads the model
             (` + speechModel + `, about 870 MB) to
             ~/.termulaa/models/. Without it, the first call downloads
             the model and the phone hears "downloading" until it is there.
transcribe   transcribes one WAV file with the vocabulary, as a call would.

~/.termulaa/vocabulary.txt holds the words Whisper should know (project
names, Hindi words), one per line; it is read on every transcription, so
edits apply at once.

Exit codes:
  0    done
  2    bad arguments, or the file is not a WAV
  255  whisper.cpp or the model is missing, the download failed, or
       whisper.cpp failed
`

const helpPair = `usage: termulaa pair -server <url> [-label <name>] <code>

Pairs this device with a rendezvous (a termulaa server). On its Settings page,
press "Pair a phone": it shows a short one-time code that expires within minutes. Redeem it here.

What it stores: ~/.termulaa/client.json (mode 0600) with the server URL
and the app token the rendezvous issued. The token is never printed. It
stays valid until revoked on the dashboard (paired devices list).

Examples:
  termulaa pair -server https://termulaa.example.com 483-920
  termulaa pair -server https://termulaa.example.com -label "ci runner" 483-920

Exit codes:
  0    paired
  2    bad arguments
  255  the rendezvous refused the code (expired or already used: get a
       fresh one), could not be reached, or the file could not be written
`

const helpNotify = `usage: termulaa notify <info|decision|blocker> "<title>" [-reply wait|terminal|link|none]
                       [-body <text>] [-from <name>] [-link <url>] [-key <key>]
       termulaa notify -cancel <key>
       termulaa notify install [-yes] | uninstall
       termulaa notify setup "<line>"

For coding agents and scripts: tells the person who runs them something, on
their phone and under Agents on their termulaa server, and gets their answer.

  info      something finished
  decision  you need an answer
  blocker   you are stopped, with nothing else to do

-reply says how they answer:
  wait      this command waits for the answer, however long, prints it and
            exits 0. Run it in the background if you can, and go on working:
              termulaa notify decision "Deploy now, or wait for the tests?" -reply wait
            Stop the command to stop waiting. A newer question with the same
            key ends it too, with an error.
  terminal  the answer is typed into your terminal, as one line and Enter. Only
            in tmux or a termulaa terminal, and only where a prompt is ready
            for it: it may come much later.
  link      they open -link and answer there
  none      there is no answer
Without it: terminal where there is one, else link if there is one, else none.

The title is one line of at most 200 characters, written to be heard, since the
phone speaks it; a longer one is refused (exit 2). Details go in -body. -from is
who tells it: by default the title of the Claude Code session it is run in, else
the tmux window's name if it was given one, else the session's folder, else the
host name. -key says which messages belong together, by default the Claude Code
session, else -from: on the phone a newer one replaces the older. -cancel takes
back what was said with a key.

termulaa mcp is the same for agents that speak MCP.

install has Claude Code tell you by itself when a session stops or asks for
permission and nobody answers at the computer within three minutes; the next
prompt there takes it back. It asks, then adds hooks to ~/.claude/settings.json,
or brings older ones up to date. uninstall takes them out.

Notifications are encrypted to a key only the phone holds, and go to every phone
of this machine's owner that has them on: the server this machine is paired with
knows them, so there is nothing to set up. setup is for a phone that listens on
another address, such as an ntfy topic: the app shows the line
"<endpoint> <age1…>", and this machine then sends only there. It writes
notify.env to $KEYKOSH_ROOT/termulaa/ when KEYKOSH_ROOT is set, else ~/.termulaa/.

Exit codes:
  0    sent, or answered
  2    bad arguments
  255  no phone to send to, the server refused or could not be reached, or the
       question ended without an answer
`

const helpMCP = `usage: termulaa mcp

"termulaa notify" as an MCP server on stdin and stdout, for a coding agent to
start. It has one tool, notify, with which the agent tells you something and
waits for your answer. Add it once:

  claude mcp add -s user termulaa -- termulaa mcp
  codex mcp add termulaa -- termulaa mcp

Codex limits how long a call may take. To let it wait, in ~/.codex/config.toml:

  [mcp_servers.termulaa]
  command = "termulaa"
  args = ["mcp"]
  tool_timeout_sec = 86400
`

const helpMachines = `usage: termulaa machines [--json]

Lists the machines connected to the rendezvous right now, one per line:
  <label>  <id>  tunnels=<n>  since=<time>
A machine not listed is offline: its agent (termulaa -rc) is not running
or cannot reach the rendezvous. Use the label (or the id, when two
machines share a label) as <machine> in shell and exec.

--json prints an array of {"id","label","port","tunnels","connected_at","url"}.

Exit codes:
  0    listed (an empty list prints a note on stderr and still exits 0)
  255  not paired (run termulaa pair), the token was rejected (pair
       again), or the rendezvous could not be reached
`

const helpExec = `usage: termulaa exec <machine> -- <command...>

Runs <command> on <machine> and streams its output here, then exits with
the command's own exit code. For a script or an agent this is the remote
equivalent of running the command locally.

How the command runs:
  The words after -- are joined with single spaces into ONE string and
  run on the machine as:  $SHELL -lc '<string>'
  (the machine's login shell, so its PATH and profile apply). Quote for
  the remote shell as you would for ssh: wrap the whole command in single
  quotes locally and it arrives intact, pipes, globs, $VARS and all.
  It runs in a pseudo-terminal (PTY): stdout and stderr arrive merged,
  in the order they were written. The bytes are exactly the command's
  own (the PTY does no output translation: \n stays \n, binary output
  is byte-clean). There is no stdin from here: a command that reads
  stdin waits for input it will never get, so give it </dev/null or a
  here-string.
  The command's own stdout is this process's stdout; termulaa's notices
  go to stderr prefixed "termulaa:".

Exit codes:
  <n>    the command's exit status, as the remote shell reports it
         (a command killed by a signal gives 128+signal, e.g. 137)
  %d    interrupted: Ctrl-C (SIGINT) is sent to the remote command as a
         keystroke, so a normal command exits with 130 of its own accord.
         A second Ctrl-C, or SIGTERM/SIGHUP, stops the command and exits.
  %d    termulaa itself failed: not paired, token rejected, machine
         offline, or the connection could not be rebuilt in time. The
         message on stderr says which and what to do.

While it runs:
  The command runs in its own tab on the machine, independent of this
  connection. If the connection drops (rendezvous restart, network
  change), termulaa reconnects with backoff for up to 15 minutes and
  resumes the output exactly where it left off; the command keeps
  running meanwhile and its exit code is still delivered even if it
  finished while disconnected. If more output arrived meanwhile than
  the machine keeps (its scrollback limit, 1 MB by default), the oldest
  part is skipped and a stderr notice says how many bytes. When
  reconnecting fails for 15 minutes, termulaa exits %d and names the
  tab, which is still visible in the browser UI on the rendezvous.
  On success the tab is removed; nothing is left behind.

Examples:
  termulaa exec laptop -- uname -a
  termulaa exec laptop -- 'cd ~/src/app && make test 2>&1 | tail -50'
  termulaa exec laptop -- 'cd ~/src/app && ./gradlew assembleRelease'   # long build: safe across network drops
  if termulaa exec laptop -- 'test -d ~/src/app'; then echo present; fi
`

const helpShell = `usage: termulaa shell <machine>

Opens an interactive login shell on <machine> in this terminal: raw
keyboard, resizes follow the window, full-screen programs (vim, top,
tmux) work. The local terminal is restored on every way out.

The shell runs in a new tab on the machine. If the connection drops,
termulaa reconnects for up to 15 minutes and repaints the screen from
the machine's own copy of it; the shell and whatever runs in it are
untouched. Keystrokes typed while disconnected are dropped. When the
shell exits (exit, Ctrl-D) the tab is removed.

Exit codes:
  <n>    the remote shell's exit status
  %d    the connection could not be rebuilt in time, or SIGTERM/SIGHUP
         ended the client: the tab is left running and its id printed;
         open it in the browser UI on the rendezvous
  2      bad arguments, or stdin is not a terminal (use exec instead)

Examples:
  termulaa shell laptop
  termulaa shell 3fa9c2e1        # by id, when two machines share a label
`

const helpAgents = `Driving termulaa from an automation agent (no TTY assumed)

1. Pair once (a person does this; it needs a code from the dashboard):
     termulaa pair -server https://termulaa.example.com <code>
   Credentials land in ~/.termulaa/client.json (0600). Nothing to export.

2. Pick a machine:
     termulaa machines --json
   Use "label" as <machine>, or "id" when labels repeat. An empty list
   means no agent is connected; nothing here can start one.

3. Run a command and read its result:
     termulaa exec <machine> -- '<command>'
   stdout is the command's merged stdout+stderr, byte for byte (a PTY
   merges them; it does not alter the bytes); the exit code is the
   command's. Quote the whole command in single
   quotes; it runs under the machine's login shell. Commands that read
   stdin must get it from the command line (</dev/null, here-strings).
   Long builds are fine: a dropped connection is resumed for up to 15
   minutes and the exit code survives a disconnect.

4. Failures, by exit code and stderr text:
   %d   "not paired"                    -> step 1
   %d   "rejected the stored token"     -> pair again (revoked on the dashboard)
   %d   "is not connected; connected:"  -> the machine is offline; the list
                                           names what is online. Wait or
                                           pick another.
   %d   "could not reconnect within"    -> the command may still be running
                                           in the named tab; the result is
                                           lost to this run. Re-run or
                                           inspect in the browser UI.
   %d  interrupted (SIGINT) before the command answered
   other the command's own exit status; read its output

5. Do not use shell from an agent: it needs a real terminal. Everything
   an agent needs is exec.
`

// helpFor renders the guide for one command, with the exit codes filled
// from the constants so the text cannot drift from the behaviour.
func helpFor(name string) string {
	switch name {
	case "pair":
		return helpPair
	case "machines":
		return helpMachines
	case "exec":
		return fmt.Sprintf(helpExec, exitInterrupt, exitTransport, exitTransport)
	case "shell":
		return fmt.Sprintf(helpShell, exitTransport)
	case "notify":
		return helpNotify
	case "run":
		return helpRun
	case "browser":
		return helpBrowser
	case "mcp":
		return helpMCP
	case "speech":
		return helpSpeech
	case "pkg":
		return helpPkg
	case "phone":
		return helpPhone
	case "agents":
		return fmt.Sprintf(helpAgents, exitTransport, exitTransport, exitTransport, exitTransport, exitInterrupt)
	}
	return ""
}

// helpTopics lists what `termulaa help <x>` accepts.
var helpTopics = []string{"pair", "machines", "shell", "exec", "notify", "browser", "run", "mcp", "speech", "pkg", "phone", "agents"}

func runHelp(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if text := helpFor(args[0]); text != "" {
		fmt.Fprint(stdout, text)
		return 0
	}
	fmt.Fprintf(stderr, "termulaa help: unknown topic %q; topics: %s\n", args[0], strings.Join(helpTopics, ", "))
	return exitUsage
}
