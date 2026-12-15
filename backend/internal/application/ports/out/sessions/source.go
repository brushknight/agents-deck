package sessions

// Source is a harness that reports what its agents' sessions do, from the
// harness's own records (Claude's transcripts today; Codex and the apps in
// I05). Reading and applying are apart: Read runs without the store's lock,
// and the Report it gives is applied under it.
type Source interface {
	// Read is what the record at transcript gained since tail, without
	// touching any agent.
	Read(transcript string, tail TranscriptTail) Report
}

// Report is what a Source read for one agent.
type Report interface {
	// Apply folds the report into e, the agent it was read for, and says
	// whether e changed. A report read for another transcript or another
	// place in it than e's now is dropped: the next read takes it.
	Apply(e *Entry) bool
}
