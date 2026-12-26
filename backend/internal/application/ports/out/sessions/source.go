package sessions

// Source is a harness that reports what its agents' sessions do, from the
// harness's own records: Claude's transcripts (claude.Source) and Codex's
// rollout logs (codex.Source). Reading and applying are apart: Read runs
// without the store's lock, and the Report it gives is applied under it.
type Source interface {
	// Read is what the record at transcript gained since tail, without
	// touching any agent.
	Read(transcript string, tail TranscriptTail) Report
}

// Report is what a Source read for one agent. The apps that run agents
// themselves (Orca, herdr, cmux) and the hand-started sessions the deck
// watches report through it too (orca.Report, herdr.Report, cmux.Report,
// claude.LiveReport): what their watcher read of the app, folded in under
// the store's lock.
type Report interface {
	// Apply folds the report into e, the agent it was read for, and says
	// whether e changed. A report read for another transcript or another
	// place in it than e's now is dropped: the next read takes it.
	Apply(e *Entry) bool
}
