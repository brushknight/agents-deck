package telegram

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// dayFolder is a v1 inbox's day folder (2026-12-03). A chat's folder is a
// number, so a re-run never moves <inbox>/<userId> into itself.
var dayFolder = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// migrateLocked turns a v1 telegram.json (one chat per bridge, no "v") into
// the current layout (s.fmu held; s.cfgs holds the v1 bridges, raw is the v1 file). In this
// order, so a crash at any point leaves the backup and is safe to run again:
//  1. telegram.json.v1.bak, written once (never over an existing one);
//  2. each paired bridge's inbox day folders move into its private chat's
//     folder (<inbox>/<userId>/<day>), batch by batch where both exist;
//  3. the new file: the private chat (its id is the user's) becomes the
//     first chat, approved, and takes the bridge's agent. An unpaired
//     bridge gets no chats.
func (s *Service) migrateLocked(raw []byte) error {
	if err := s.backupLocked(raw, 1); err != nil {
		return err
	}
	bak := s.Path + ".v1.bak"
	now := time.Now()
	for i := range s.cfgs {
		c := &s.cfgs[i]
		if c.UserID == 0 {
			continue
		}
		if err := moveDays(filepath.Join(s.Dir, c.ID, "inbox"), c.UserID); err != nil {
			return fmt.Errorf("telegram %s: moving the inbox into the private chat: %w", c.ID, err)
		}
		c.ensureDM(now)
	}
	if err := s.writeLocked(); err != nil {
		return err
	}
	s.logf("telegram: telegram.json moved to v%d (chats); the v1 file is kept as %s", fileVersion, filepath.Base(bak))
	return nil
}

// moveDays moves a v1 inbox's day folders into <inbox>/<chat>/.
func moveDays(inbox string, chat int64) error {
	entries, err := os.ReadDir(inbox)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dst := filepath.Join(inbox, strconv.FormatInt(chat, 10))
	for _, e := range entries {
		if !e.IsDir() || !dayFolder.MatchString(e.Name()) {
			continue
		}
		tmp := filepath.Join(inbox, ".move-"+e.Name())
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return err
		}
		if err := filestore.Rename(filepath.Join(inbox, e.Name()), filepath.Join(tmp, e.Name())); err != nil {
			return err
		}
		if err := mergeDir(tmp, dst); err != nil {
			return err
		}
	}
	// A crash between the two renames above leaves a .move-<day> folder.
	left, _ := filepath.Glob(filepath.Join(inbox, ".move-*"))
	for _, tmp := range left {
		if err := mergeDir(tmp, dst); err != nil {
			return err
		}
	}
	return nil
}

// backupLocked keeps a file of version v as telegram.json.v<v>.bak before it
// is moved up: written once, never over an existing one.
func (s *Service) backupLocked(raw []byte, v int) error {
	bak := fmt.Sprintf("%s.v%d.bak", s.Path, v)
	f, err := os.OpenFile(bak, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		_, werr := f.Write(raw)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			os.Remove(bak)
			return fmt.Errorf("telegram.json: writing the v%d backup: %w", v, errors.Join(werr, cerr))
		}
	case !errors.Is(err, os.ErrExist):
		return fmt.Errorf("telegram.json: writing the v%d backup: %w", v, err)
	}
	return nil
}
