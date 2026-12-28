package main

// agentctl machines view-password: this machine's view password. The other
// machines of the workspace ask for it before they show this machine's
// dashboard; without one, viewing is off.

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	viewsvc "github.com/brushknight/agents-deck/backend/internal/application/services/view"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

func viewPasswordCmd(args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	status := func() (*viewsvc.Status, error) {
		var r machinesReply
		err := call("GET", "/local/machines", nil, &r)
		return r.ViewPassword, err
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			return errors.New(machinesUsage)
		}
		st, err := status()
		if err != nil {
			return err
		}
		fmt.Println(viewStatusLine(st))
		return nil
	case "set", "reset":
		reset := args[0] == "reset"
		rest, yes := args[1:], false
		if reset {
			rest, yes = withYes(rest)
		}
		generate := len(rest) == 1 && rest[0] == "--generate"
		if len(rest) != 0 && !generate {
			return errors.New(machinesUsage)
		}
		st, err := status()
		if err != nil {
			return err
		}
		in := &secretReader{}
		body := map[string]string{}
		path := "/local/machines/view-password"
		switch {
		case reset:
			path += "/reset"
			if err := askFirst(yes, "Set a new view password without the current one? Every open view ends, no lock is lifted, and agentctl doctor says so for a day. [y/N] ", "not changed"); err != nil {
				return err
			}
		case st != nil && st.Set:
			// A set password is changed only with that password.
			if body["current"], err = in.ask("Current view password: "); err != nil {
				return err
			}
		}
		if generate {
			body["password"], err = generatedPassword(rand.Reader)
		} else {
			body["password"], err = askViewPassword(in)
		}
		if err != nil {
			return err
		}
		if err := call("POST", path, body, nil); err != nil {
			return err
		}
		if generate {
			fmt.Println(body["password"])
			fmt.Fprintln(os.Stderr, "this is the view password, shown once: keep it somewhere safe")
		}
		fmt.Fprintln(os.Stderr, "the other machines of the workspace can view this one with that password; every view that was open has ended")
		if reset {
			fmt.Fprintln(os.Stderr, "machines that were locked out stay locked out; agentctl doctor says for a day that the password was reset")
		}
		return nil
	case "clear":
		rest, yes := withYes(args[1:])
		if len(rest) != 0 {
			return errors.New(machinesUsage)
		}
		st, err := status()
		if err != nil {
			return err
		}
		if st != nil && !st.Set {
			fmt.Println("viewing is off already: no view password is set")
			return nil
		}
		if err := askFirst(yes, "Turn viewing off? No machine can view this one until you set a view password again. [y/N] ", "not changed"); err != nil {
			return err
		}
		current, err := (&secretReader{}).ask("Current view password: ")
		if err != nil {
			return err
		}
		if err := call("POST", "/local/machines/view-password/clear", map[string]string{"current": current}, nil); err != nil {
			return err
		}
		fmt.Println("viewing is off: no machine can view this one")
		return nil
	}
	return errors.New(machinesUsage)
}

// viewStatusLine says whether this machine can be viewed.
func viewStatusLine(st *viewsvc.Status) string {
	switch {
	case st == nil:
		return "this machine can't be viewed from another one (it is in no workspace, or its service is older)"
	}
	line := "viewing is off: no view password is set (agentctl machines view-password set)"
	if st.Set {
		line = "the other machines can view this one with its view password, set " + st.Since.Local().Format("2 Jan 2006 15:04")
	}
	if !st.First.IsZero() {
		line += "\nviewing was turned on " + st.First.Local().Format("2 Jan 15:04") + " with a first password (by " + st.FirstBy + "): if that wasn't you, set your own with agentctl machines view-password reset"
	}
	if !st.Reset.IsZero() {
		line += "\nit was reset without the old one (by " + st.ResetBy + "): if that wasn't you, set your own with agentctl machines view-password reset"
	}
	return line
}

// secretReader reads passwords: from the terminal without showing them,
// or one per line from a pipe. One reader for a whole command, so a pipe's
// second line isn't lost in the first read's buffer.
type secretReader struct {
	piped *bufio.Reader
}

func (s *secretReader) ask(prompt string) (string, error) {
	if stdinIsTerminal() {
		return askPassword(prompt)
	}
	if s.piped == nil {
		s.piped = bufio.NewReader(os.Stdin)
	}
	line, err := s.piped.ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("no password on stdin: one line each, the current one first when one is set")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// askViewPassword asks for the new password twice, without showing it. From
// a pipe it reads one line.
func askViewPassword(in *secretReader) (string, error) {
	first, err := in.ask(fmt.Sprintf("New view password (at least %d characters): ", viewpass.MinLength))
	if err != nil {
		return "", err
	}
	if err := viewpass.CheckPassword(first); err != nil {
		return "", err
	}
	if !stdinIsTerminal() {
		return first, nil
	}
	again, err := in.ask("Again: ")
	if err != nil {
		return "", err
	}
	if again != first {
		return "", errors.New("the two don't match: nothing was changed")
	}
	return first, nil
}

// generatedPassword is a new random view password: 25 letters and digits
// in five groups, about 125 bits.
func generatedPassword(random io.Reader) (string, error) {
	const letters = "abcdefghijkmnpqrstuvwxyz23456789" // 32, none that look alike
	b := make([]byte, 25)
	if _, err := io.ReadFull(random, b); err != nil {
		return "", err
	}
	groups := make([]string, 0, 5)
	for i := 0; i < len(b); i += 5 {
		var g strings.Builder
		for _, c := range b[i : i+5] {
			g.WriteByte(letters[int(c)%len(letters)])
		}
		groups = append(groups, g.String())
	}
	return strings.Join(groups, "-"), nil
}

// viewsReply is GET /local/machines/views.
type viewsReply struct {
	Views  []viewsvc.Session
	Locked []viewsvc.Lock
	All    viewsvc.Guard // the count across all machines
}

// viewsCmd is agentctl machines views: who views this machine, and ending
// a view.
func viewsCmd(args []string) error {
	switch {
	case len(args) == 0:
		var r viewsReply
		if err := call("GET", "/local/machines/views", nil, &r); err != nil {
			return err
		}
		printViews(os.Stdout, r, time.Now())
		return nil
	case args[0] == "end" && len(args) <= 2:
		body := map[string]string{}
		if len(args) == 2 {
			body["name"] = args[1]
		}
		var r struct{ Ended int }
		if err := call("POST", "/local/machines/views/end", body, &r); err != nil {
			return err
		}
		switch {
		case r.Ended == 0 && len(args) == 2:
			fmt.Printf("%s isn't viewing this machine\n", args[1])
		case r.Ended == 0:
			fmt.Println("no machine is viewing this one")
		case r.Ended == 1:
			fmt.Println("ended 1 view: that machine needs the password again")
		default:
			fmt.Printf("ended %d views: those machines need the password again\n", r.Ended)
		}
		return nil
	}
	return errors.New(machinesUsage)
}

func printViews(w io.Writer, r viewsReply, now time.Time) {
	switch {
	case r.All.Unreadable != "":
		fmt.Fprintf(w, "no machine can view this one: the count of wrong passwords can't be read (%s)\n", r.All.Unreadable)
	case now.Before(r.All.LockedUntil):
		fmt.Fprintf(w, "no machine can view this one until %s: too many wrong passwords from all machines together (%s left)\n",
			r.All.LockedUntil.Local().Format("2 Jan 15:04"), humanAgo(r.All.LockedUntil.Sub(now)))
	}
	if len(r.Views) == 0 && len(r.Locked) == 0 {
		fmt.Fprintln(w, "no machine is viewing this one")
		return
	}
	for _, v := range r.Views {
		fmt.Fprintf(w, "%s is viewing this machine since %s (asked by %s), until %s at the latest\n",
			v.Viewer, v.Opened.Local().Format("15:04"), v.By, v.Expires.Local().Format("15:04"))
	}
	for _, l := range r.Locked {
		fmt.Fprintf(w, "%s is locked out until %s (too many wrong passwords, %s left)\n",
			l.Viewer, l.Until.Local().Format("2 Jan 15:04"), humanAgo(l.Until.Sub(now)))
	}
}
