package main

// agentctl machines view-password: this machine's view password. The other
// machines of the workspace ask for it before they show this machine's
// dashboard; without one, viewing is off.

import (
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
	switch args[0] {
	case "status":
		if len(args) != 1 {
			return errors.New(machinesUsage)
		}
		var r machinesReply
		if err := call("GET", "/local/machines", nil, &r); err != nil {
			return err
		}
		fmt.Println(viewStatusLine(r.ViewPassword))
		return nil
	case "set":
		generate := len(args) == 2 && args[1] == "--generate"
		if len(args) != 1 && !generate {
			return errors.New(machinesUsage)
		}
		var password string
		var err error
		if generate {
			password, err = generatedPassword(rand.Reader)
		} else {
			password, err = askViewPassword()
		}
		if err != nil {
			return err
		}
		var st viewsvc.Status
		if err := call("POST", "/local/machines/view-password", map[string]string{"password": password}, &st); err != nil {
			return err
		}
		if generate {
			fmt.Println(password)
			fmt.Fprintln(os.Stderr, "this is the view password, shown once: keep it somewhere safe")
		}
		fmt.Fprintln(os.Stderr, "the other machines of the workspace can view this one with that password; every view that was open has ended")
		return nil
	case "clear":
		rest, yes := withYes(args[1:])
		if len(rest) != 0 {
			return errors.New(machinesUsage)
		}
		if err := askFirst(yes, "Turn viewing off? No machine can view this one until you set a view password again. [y/N] ", "not changed"); err != nil {
			return err
		}
		if err := call("POST", "/local/machines/view-password/clear", nil, nil); err != nil {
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
	case !st.Set:
		return "viewing is off: no view password is set (agentctl machines view-password set)"
	}
	return "the other machines can view this one with its view password, set " + st.Since.Local().Format("2 Jan 2006 15:04")
}

// askViewPassword asks for the new password twice, without showing it. From
// a pipe it reads one line.
func askViewPassword() (string, error) {
	first, err := askPassword(fmt.Sprintf("New view password (at least %d characters): ", viewpass.MinLength))
	if err != nil {
		return "", err
	}
	if err := viewpass.CheckPassword(first); err != nil {
		return "", err
	}
	if !isTerminal() {
		return first, nil
	}
	again, err := askPassword("Again: ")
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
