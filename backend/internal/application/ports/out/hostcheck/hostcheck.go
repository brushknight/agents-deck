// Package hostcheck is the port for what agentctl doctor looks at on this
// computer: the login shell, the tools on the login PATH, the data folder,
// the service, the ports, the other machines and config.json. agentctl
// fills it from the machine; tests fill it with made-up answers.
package hostcheck

// Host is the computer the checks run on. A nil func is a part this
// computer doesn't have (Machines: no other machines; Linger: not systemd).
type Host struct {
	OS         string                 // GOOS
	Shell      string                 // the login shell
	LookPath   func(string) string    // a tool on the login PATH, "" for none
	Run        func(...string) string // a command's output, "" on failure
	DataDir    string                 // the data folder
	Writable   func(dir string) error // can the data folder be written
	TmuxSocket string                 // the tmux server agents run on
	Running    func() (string, bool)  // the service's version, and whether it answers
	// TmuxProblem: the service says tmux hasn't answered it for a while
	// ("": it answers, or the service couldn't be asked). nil: not asked.
	TmuxProblem func() string
	PortFree    func(addr string) bool  // nothing listens on addr now
	Machines    func() []Machine        // multi-node: the service's view of the other machines
	Login       Registration            // what starts the service at login
	Linger      func() (on, known bool) // Linux: systemd keeps the user's services after logout
	LingerFix   string                  // how to turn linger on
	Config      Config
	// Separate: AGENTSTERM_HOME points at a data folder of its own (a test
	// instance). The login item is the main deck's, so it is left alone.
	Separate bool
	// TestKeys is the folder a test deck keeps its keys in, in files
	// instead of the login Keychain ("" for every other deck).
	TestKeys string
	AwayWord string // what screens call a machine that can't be reached

	// ClockProblem: the service says another machine's clock is too far
	// from this one's ("": none is, or the service couldn't be asked).
	// nil: not asked.
	ClockProblem func() string
	// FeedProblem: the service says its shared feed can't be opened, so
	// projects, links and the map can't be changed ("": it opened, or the
	// service couldn't be asked). nil: not asked.
	FeedProblem func() string
	// FolderProblem: the service says some of this machine's project
	// folders can't be used, naming the projects ("": all can, or the
	// service couldn't be asked). nil: not asked.
	FolderProblem func() string
	// WorkspaceProblems: the service says how the machines of its
	// workspace can be stuck, with a fix each (none: nothing, or the
	// service couldn't be asked). nil: not asked.
	WorkspaceProblems func() []Problem
	// Removed: the service says another machine removed this one from
	// its workspace (RemovedLine's words; "": it wasn't, it joined one
	// since, it left again, or the service couldn't be asked). A fact,
	// not a problem: nil: not asked.
	Removed func() string
	// HerdrMachines: the machines saved in herdr that the service reads
	// ("herdrMachines" in config.json), and how its last read of each went
	// (none: off, or the service couldn't be asked). nil: not asked.
	HerdrMachines func() []HerdrMachine
}

// HerdrMachine is a machine saved in herdr, as the service last read it.
type HerdrMachine struct {
	Label     string
	Reachable bool
	Checked   bool // read at least once
	Error     string
}

// Problem is something the service says is wrong, and how to fix it.
type Problem struct {
	Detail, Fix string
}

// Machine is another machine, as the service sees it.
type Machine struct {
	Name      string
	Reachable bool
	OneWay    bool // it reaches this machine, this machine can't reach it
	RTTMs     int
}

// Registration is what starts the service at login.
type Registration struct {
	Kind       string // "launchd", "systemd", "startup entry"
	Registered bool
	Where      string
	Note       string // e.g. registered for another agentctl
}

// Config is what config.json says.
type Config struct {
	LocalAddr  string // the dashboard
	DeviceAddr string // the network listener, "" for off
	Broken     bool   // config.json can't be read
	Problem    string // the problem line status and the dashboard show, "" for none
}
