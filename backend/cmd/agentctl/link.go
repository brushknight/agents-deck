package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing/fstest"
	"text/tabwriter"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/device"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/demo"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/serial"
)

func linkCmd(args []string) error {
	if len(args) == 0 {
		return linkStatus()
	}
	switch args[0] {
	case "status":
		return linkStatus()
	case "ports":
		return linkPorts()
	case "add":
		return linkAdd(args[1:])
	case "rm", "remove":
		if len(args) != 2 {
			return errors.New("usage: agentctl link rm <port>")
		}
		return printEdit(editConfig(local.ConfigEdit{Op: "link-rm", Port: args[1]}))
	case "sim":
		return linkSim(args[1:])
	case "check":
		return linkCheck(args[1:])
	case "wifi":
		return linkWifi(args[1:])
	case "update":
		return linkUpdate(args[1:])
	case "pair":
		if len(args) != 2 {
			return errors.New("usage: agentctl link pair <board>")
		}
		if err := call("POST", "/local/devices/"+args[1]+"/repair", nil, nil); err != nil {
			return err
		}
		fmt.Printf("%s: its certificate no longer works. On USB and approved, it pairs again by itself (a new key and certificate).\n", args[1])
		return nil
	}
	return errors.New("usage: agentctl link [status | ports | add <port> [--baud N] | rm <port> | sim | check <port> | wifi <board> | pair <board> | update <board> --image FILE --board B --version V]")
}

type linkState struct {
	Ports       []boardlink.PortStatus
	Boards      []boardlink.LinkInfo
	WifiDefault string
}

func linkStatus() error {
	var res linkState
	if err := call("GET", "/local/link", nil, &res); err != nil {
		return err
	}
	if len(res.Boards) > 0 {
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "BOARD\tVIA\tFROM\tSINCE\tWI-FI\tBLUETOOTH")
		for _, b := range res.Boards {
			via := map[string]string{boardlink.OverSerial: "usb", boardlink.OverWifi: "wifi", boardlink.OverBLE: "bluetooth"}[b.Transport]
			wifi := netLine(b.Net)
			if b.DefaultWifi != "" {
				wifi += " · " + b.DefaultWifi
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", b.Board, via, b.Where, decklink.Ago(b.Since), wifi, bleLine(b))
		}
		_ = tw.Flush()
		fmt.Println()
	}
	if res.WifiDefault != "" {
		fmt.Printf("default Wi-Fi network: %s (sent to approved boards on USB or Bluetooth)\n\n", res.WifiDefault)
	} else {
		fmt.Println("no default Wi-Fi network (agentctl link wifi --default --ssid NAME)")
		fmt.Println()
	}
	if len(res.Ports) == 0 {
		fmt.Println("no serial ports registered: plug a board in, then `agentctl link ports` and `agentctl link add <port>`")
		return nil
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "PORT\tBAUD\tSTATE\tBOARD\tSINCE")
	for _, p := range res.Ports {
		state := p.State
		if p.Problem != "" {
			state += ": " + p.Problem
		}
		since := ""
		if !p.Since.IsZero() {
			since = decklink.Ago(p.Since)
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\n", p.Path, p.Baud, state, p.Board, since)
	}
	return tw.Flush()
}

func linkPorts() error {
	registered := map[string]bool{}
	for _, p := range loadConfig().Link.Ports {
		registered[p.Path] = true
	}
	ports := decklink.CandidatePorts()
	if len(ports) == 0 {
		fmt.Println("no USB serial ports found: plug the board in (and use a data cable)")
		return nil
	}
	infos := map[string]serialports.Info{}
	if all, err := serial.List(); err == nil {
		for _, i := range all {
			infos[i.Path] = i
		}
	}
	for _, p := range ports {
		mark := "  "
		if registered[p] {
			mark = "✓ "
		}
		fmt.Println(mark + p + portNote(infos[p]))
	}
	fmt.Println("\nregister one with: agentctl link add <port>   (only registered ports are ever opened)")
	return nil
}

func linkAdd(args []string) error {
	fs := flag.NewFlagSet("link add", flag.ExitOnError)
	baud := fs.Int("baud", 115200, "baud rate (boards with native USB ignore it)")
	var port string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		port, args = args[0], args[1:]
	}
	_ = fs.Parse(args)
	if port == "" {
		return errors.New("usage: agentctl link add <port> [--baud N]   (see agentctl link ports)")
	}
	if _, err := os.Stat(port); err != nil {
		fmt.Fprintf(os.Stderr, "note: %s isn't there right now; it's used whenever it appears\n", port)
	}
	return printEdit(editConfig(local.ConfigEdit{Op: "link-add", Port: port, Baud: *baud}))
}

// printEdit shows what a config edit says it did.
func printEdit(msg string, err error) error {
	if err != nil {
		return err
	}
	fmt.Println(msg)
	return nil
}

func linkSim(args []string) error {
	fs := flag.NewFlagSet("link sim", flag.ExitOnError)
	id := fs.String("id", "sim-board", "board id (a new id is a new board to approve)")
	fields := fs.String("fields", "tile,prompt", "field groups: tile, card, prompt, numbers")
	asJSON := fs.Bool("json", false, "speak the legacy JSON-lines format")
	_ = fs.Parse(args)
	f, err := decklink.SimFields(*fields)
	if err != nil {
		return err
	}
	conn, err := decklink.DialSim(paths.FindSocket())
	if err != nil {
		return fmt.Errorf("is the daemon running? %w", err)
	}
	defer conn.Close()
	b := decklink.NewSimBoard(conn, *id, version, f, *asJSON, os.Stdout)
	done := make(chan error, 1)
	go func() { done <- b.Run() }()
	fmt.Fprintln(os.Stderr, "a simulated board on the deck. commands: answer <agent> <key>, focus|interrupt|dismiss|resume <agent>, move <agent> <slot>, hats, live, state, quit")
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			w := strings.Fields(sc.Text())
			if len(w) == 0 {
				continue
			}
			if w[0] == "quit" || w[0] == "exit" {
				os.Exit(0)
			}
			if err := decklink.SimCommand(b, w); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		}
		done <- nil
	}()
	return <-done
}

func linkCheck(args []string) error {
	fs := flag.NewFlagSet("link check", flag.ExitOnError)
	baud := fs.Int("baud", 115200, "baud rate")
	secs := fs.Int("seconds", 20, "how long to watch the board")
	var port string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		port, args = args[0], args[1:]
	}
	_ = fs.Parse(args)
	if port == "" {
		return errors.New("usage: agentctl link check <port> [--baud N] [--seconds N]")
	}
	for _, p := range loadConfig().Link.Ports {
		if p.Path == port {
			return fmt.Errorf("the daemon uses %s: `agentctl link rm %s` first (add it back after)", port, port)
		}
	}
	f, err := decklink.OpenPort(port, *baud)
	if err != nil {
		return err
	}
	defer f.Close()
	core, stop, err := linkCheckCore()
	if err != nil {
		return err
	}
	defer stop()
	fails, err := decklink.Check(core, f, os.Stdout, time.Duration(*secs)*time.Second)
	if err != nil {
		return err
	}
	if fails > 0 {
		return fmt.Errorf("%d checks failed", fails)
	}
	fmt.Println("all checks passed")
	return nil
}

// netLine is a board's Wi-Fi in a few words: "connected · 192.0.2.23 · -58 dBm".
func netLine(n *boardlink.NetInfo) string {
	if n == nil {
		return "-"
	}
	parts := []string{n.Wifi}
	if n.IP != "" {
		parts = append(parts, n.IP)
	}
	if n.RSSI != 0 {
		parts = append(parts, fmt.Sprintf("%d dBm", n.RSSI))
	}
	if !n.HasCert && n.Wifi != "not supported" {
		parts = append(parts, "no certificate yet")
	}
	return strings.Join(parts, " · ")
}

// bleLine is a board's Bluetooth as it reports it, and the uplink
// preference it holds: "connected · uplink auto", "-" without Bluetooth.
func bleLine(b boardlink.LinkInfo) string {
	if b.Net == nil || b.Net.BLE == "" {
		return "-"
	}
	parts := []string{b.Net.BLE}
	if b.Net.Uplink != "" {
		parts = append(parts, "uplink "+b.Net.Uplink)
	}
	if b.UplinkNote != "" {
		parts = append(parts, b.UplinkNote)
	}
	return strings.Join(parts, " · ")
}

// linkWifi sends Wi-Fi credentials to a board on USB serial or Bluetooth. The password is
// asked for without echo (so it stays out of the shell's history), goes to
// the daemon over the unix socket and on to the board; nothing keeps it.
func linkWifi(args []string) error {
	fs := flag.NewFlagSet("link wifi", flag.ExitOnError)
	ssid := fs.String("ssid", "", "the network's name")
	password := fs.String("password", "", "the password (leave out to be asked; \"\" with --open)")
	open := fs.Bool("open", false, "an open network, no password")
	forget := fs.Bool("forget", false, "make the board forget its Wi-Fi network")
	def := fs.Bool("default", false, "set the default network: boards on USB or Bluetooth get it by themselves")
	forgetDef := fs.Bool("forget-default", false, "clear the default network (boards keep what they have)")
	useDef := fs.Bool("use-default", false, "the board follows the default network again (undoes its own --ssid)")
	var board string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		board, args = args[0], args[1:]
	}
	_ = fs.Parse(args)
	if board == "" && fs.NArg() > 0 {
		board = fs.Arg(0)
	}
	if *forgetDef {
		if err := call("POST", "/local/link/wifi-default", map[string]any{"forget": true}, nil); err != nil {
			return err
		}
		fmt.Println("default network cleared: boards keep the network they have, new ones get none.")
		return nil
	}
	if *useDef {
		if board == "" {
			return errors.New("usage: agentctl link wifi <board> --use-default")
		}
		var res struct {
			Sent    bool
			Message string
		}
		if err := call("POST", "/local/link/wifi", map[string]any{"device": board, "useDefault": true}, &res); err != nil {
			return err
		}
		fmt.Printf("%s follows the default network again: %s.\n", board, res.Message)
		return nil
	}
	if *def && board != "" {
		return errors.New("--default sets the deck's default network, for every board: leave out the board")
	}
	if (!*def && board == "") || (*ssid == "" && !*forget) || (*def && *forget) {
		return errors.New("usage: agentctl link wifi <board> --ssid NAME [--password PW | --open]   or   agentctl link wifi <board> --forget\n" +
			"       agentctl link wifi --default --ssid NAME [--open]   or   agentctl link wifi --forget-default   or   agentctl link wifi <board> --use-default")
	}
	pw := *password
	passwordGiven := false
	fs.Visit(func(f *flag.Flag) { passwordGiven = passwordGiven || f.Name == "password" })
	if !*forget && !*open && !passwordGiven {
		var err error
		if pw, err = askPassword("Wi-Fi password for " + *ssid + ": "); err != nil {
			return err
		}
		if pw == "" {
			return errors.New("no password: for an open network use --open")
		}
	}
	if *open {
		pw = ""
	}
	if !*forget {
		if err := device.CheckWifi(*ssid, pw); err != nil {
			return err
		}
	}
	if *def {
		if err := call("POST", "/local/link/wifi-default", map[string]any{"ssid": *ssid, "password": pw}, nil); err != nil {
			return err
		}
		fmt.Printf("default network %s set (password in the secret store). Approved boards on USB or Bluetooth and paired\n"+
			"for Wi-Fi get it by themselves, unless one has its own (agentctl link wifi <board> --ssid); `agentctl link` shows how it went.\n", *ssid)
		return nil
	}
	body := map[string]any{"device": board, "ssid": *ssid, "password": pw, "forget": *forget}
	if err := call("POST", "/local/link/wifi", body, nil); err != nil {
		return err
	}
	if *forget {
		fmt.Printf("%s forgot its Wi-Fi network: it connects over USB or Bluetooth only.\n", board)
		return nil
	}
	fmt.Printf("%s stored the network. Testing it", board)
	// The board tries the network once and reports (NetStatus): wait for it.
	deadline := time.Now().Add(30 * time.Second)
	last := ""
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		fmt.Print(".")
		var res linkState
		if call("GET", "/local/link", nil, &res) != nil {
			continue
		}
		for _, b := range res.Boards {
			if b.Board != board || b.Transport == boardlink.OverWifi || b.Net == nil {
				continue
			}
			last = b.Net.Wifi
			switch b.Net.Wifi {
			case "connected", "set, off while on USB":
				if b.Net.IP == "" { // not tested yet
					continue
				}
				fmt.Printf("\nit works: %s.\n", netLine(b.Net))
				fmt.Println("Unplugged from this computer (on another USB power supply) it now connects over Wi-Fi.")
				return nil
			case "wrong password", "network not found", "failed":
				fmt.Println()
				return fmt.Errorf("the board couldn't join %s: %s. Run agentctl link wifi again", *ssid, b.Net.Wifi)
			}
		}
	}
	fmt.Println()
	if last == "" {
		fmt.Println("the board didn't report back; `agentctl link` shows its Wi-Fi state once it does.")
	} else {
		fmt.Printf("still %s; `agentctl link` shows the outcome.\n", last)
	}
	return nil
}

// askPassword reads a line from the terminal without echoing it (or from
// stdin when it isn't a terminal).
func askPassword(prompt string) (string, error) {
	fi, _ := os.Stdin.Stat()
	tty := fi != nil && fi.Mode()&os.ModeCharDevice != 0
	if tty {
		fmt.Fprint(os.Stderr, prompt)
		restore, err := echoOff(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("can't hide the password as you type (%v): pass --password", err)
		}
		defer func() {
			restore()
			fmt.Fprintln(os.Stderr)
		}()
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// linkCheckCore is the deck `agentctl link check` plays: the demo fleet in
// a store of its own and a registry and audit log in a temporary folder, so
// nothing reaches your real agents or devices. stop ends the fleet and
// removes the folder.
func linkCheckCore() (core decklink.Core, stop func(), err error) {
	dir, err := os.MkdirTemp("", "deck-link-check")
	if err != nil {
		return nil, nil, err
	}
	st := store.New(nil, "link check", "demo")
	dm, err := demo.Load(st)
	if err != nil {
		os.RemoveAll(dir)
		return nil, nil, err
	}
	ctx, stopFleet := context.WithCancel(context.Background())
	go dm.Run(ctx)
	srv := &server.Server{Store: st, Ctl: dm, Static: fstest.MapFS{},
		Devices: &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}},
		Audit:   &devices.Audit{Path: filepath.Join(dir, "audit.log")}}
	return srv, func() { stopFleet(); os.RemoveAll(dir) }, nil
}
