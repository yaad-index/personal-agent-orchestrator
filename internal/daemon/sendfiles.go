package daemon

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/yaad-index/personal-agent-orchestrator/internal/access"
	"github.com/yaad-index/personal-agent-orchestrator/internal/agentops"
	"github.com/yaad-index/personal-agent-orchestrator/internal/mcpsrv"
	"github.com/yaad-index/personal-agent-orchestrator/internal/outfile"
	"github.com/yaad-index/personal-agent-orchestrator/internal/workfile"
)

// fileLayer is what send_file needs of the layer: how many files a send
// takes, and the send itself.
type fileLayer interface {
	FilesPerCall() int
	SendFiles(ctx context.Context, agent, text string, files []outfile.File) (string, error)
}

// fileSender is send_file (ADR-0118): an agent's own files, read by pao
// through the directory each is in, sent to its user by the layer.
type fileSender struct {
	owned ownedFiles
	layer fileLayer
}

var _ mcpsrv.FileSender = fileSender{}

// maxSent is the largest file send_file reads. Every channel carries less,
// so a larger one could go nowhere.
const maxSent = agentops.MaxFile

func (s fileSender) SendFiles(ctx context.Context, who access.Subject, paths []string, text string) (mcpsrv.FilesSent, error) {
	if n := s.layer.FilesPerCall(); len(paths) > n {
		return mcpsrv.FilesSent{}, fmt.Errorf("%d files, more than the %d one send takes", len(paths), n)
	}
	files := make([]outfile.File, 0, len(paths))
	for _, p := range paths {
		data, err := s.read(who, p)
		if err != nil {
			return mcpsrv.FilesSent{}, err
		}
		files = append(files, outfile.New(filepath.Base(p), data))
	}
	to, err := s.layer.SendFiles(ctx, who.Name, text, files)
	if err != nil {
		return mcpsrv.FilesSent{}, err
	}
	out := mcpsrv.FilesSent{To: to, Files: make([]mcpsrv.SentFile, 0, len(files))}
	for _, f := range files {
		out.Files = append(out.Files, mcpsrv.SentFile{Name: f.Name, Type: f.Type, Size: int64(len(f.Data))})
	}
	return out, nil
}

// Present implements mcpsrv.FileSender: each path is a regular file of
// who's own, there now, looked at through the directory it is in as read
// does. A file that is missing or not who's is refused alike. read checks
// again as it opens each.
func (s fileSender) Present(who access.Subject, paths []string) error {
	for _, p := range paths {
		notOwned := fmt.Errorf("%s: %w", p, mcpsrv.ErrNotOwned)
		if who.Kind != access.KindAgent {
			return notOwned
		}
		dir, rel, ok := s.owned.Place(who.Name, p)
		if !ok {
			return notOwned
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return notOwned
		}
		info, err := root.Stat(rel)
		_ = root.Close()
		switch {
		case err != nil:
			return notOwned
		case !info.Mode().IsRegular():
			return fmt.Errorf("%s: not a file of its own", p)
		}
	}
	return nil
}

// read reads one of who's own files (ADR-0118 point 4): a regular file of its
// own, where it really is, through the directory it is in opened as an
// os.Root, so nothing it reads is past that directory whatever a link says by
// then. A file that is missing or not who's is refused alike.
func (s fileSender) read(who access.Subject, path string) ([]byte, error) {
	notOwned := fmt.Errorf("%s: %w", path, mcpsrv.ErrNotOwned)
	if who.Kind != access.KindAgent {
		return nil, notOwned
	}
	dir, rel, ok := s.owned.Place(who.Name, path)
	if !ok {
		return nil, notOwned
	}
	return readIn(dir, rel, path)
}

// readIn reads rel in dir, opened as an os.Root, as path: a regular file with
// no second name, checked as it is opened, whatever was there when it was
// placed. A link in its place by then is followed only within dir, as the
// os.Root has it. The open never waits, so a named pipe is refused, not
// waited on.
func readIn(dir, rel, path string) ([]byte, error) {
	notOwned := fmt.Errorf("%s: %w", path, mcpsrv.ErrNotOwned)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, notOwned
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(rel, os.O_RDONLY|workfile.NoBlock, 0)
	if err != nil {
		return nil, notOwned
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || workfile.Links(info) > 1 {
		return nil, fmt.Errorf("%s: not a file of its own", path)
	}
	if info.Size() > maxSent {
		return nil, fmt.Errorf("%s: it is larger than %d MB, more than any channel carries", path, maxSent>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSent+1))
	switch {
	case err != nil:
		return nil, err
	case len(data) > maxSent:
		return nil, fmt.Errorf("%s: it is larger than %d MB, more than any channel carries", path, maxSent>>20)
	}
	return data, nil
}
