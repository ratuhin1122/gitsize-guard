package history

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

// process is a running git command whose output is read as a stream.
type process struct {
	cmd    *exec.Cmd
	name   string
	cancel context.CancelFunc
	in     io.WriteCloser // nil unless started with input
	out    *bufio.Reader
	stderr bytes.Buffer
}

func (s *scan) start(input bool, args ...string) (*process, error) {
	ctx, cancel := context.WithCancel(s.ctx)
	p := &process{cmd: command(ctx, s.dir, args...), name: args[0], cancel: cancel}
	p.cmd.Stderr = &p.stderr
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	p.out = bufio.NewReaderSize(stdout, 1<<16)
	if input {
		if p.in, err = p.cmd.StdinPipe(); err != nil {
			cancel()
			return nil, err
		}
	}
	// On Windows git may be a launcher whose child outlives it and keeps the
	// pipes open. Closing our ends unblocks reads and writes at the deadline.
	p.cmd.Cancel = func() error {
		_ = stdout.Close()
		if p.in != nil {
			_ = p.in.Close()
		}
		return p.cmd.Process.Kill()
	}
	if err := p.cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	return p, nil
}

// field returns the next NUL-terminated field; ok is false at the end.
func (p *process) field() (f string, ok bool, err error) {
	f, err = p.out.ReadString(0)
	if err == io.EOF {
		if f != "" {
			return "", false, p.unexpected("output that ends mid-field")
		}
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return f[:len(f)-1], true, nil
}

func (p *process) unexpected(what string) error {
	return fmt.Errorf("unexpected output from git %s: %s", p.name, what)
}

// wait collects the exit status once all output has been read.
func (p *process) wait() error {
	defer p.cancel()
	if err := p.cmd.Wait(); err != nil {
		return fmt.Errorf("git %s: %w: %s", p.name, err, strings.TrimSpace(p.stderr.String()))
	}
	return nil
}

// stop ends the command if it is still running, discarding unread output.
func (p *process) stop() {
	p.cancel()
	_ = p.cmd.Wait()
}

// sizer looks up raw blob sizes; -1 means not stored locally.
type sizer interface {
	sizes(blobs []change) ([]int64, error)
	close()
}

const sizeFormat = "--batch-check=%(objectname) %(objecttype) %(objectsize)"

// batchSizer asks one long-running git cat-file for sizes. It reads object
// headers only, never contents.
type batchSizer struct {
	scan *scan
	p    *process
}

func (b *batchSizer) sizes(blobs []change) ([]int64, error) {
	if len(blobs) == 0 {
		return nil, nil
	}
	if b.p == nil {
		var err error
		if b.p, err = b.scan.start(true, "cat-file", sizeFormat); err != nil {
			return nil, err
		}
	}
	p := b.p
	// Write from a goroutine: git answers as it reads, and would block on a
	// full output pipe if nothing drained it meanwhile.
	written := make(chan error, 1)
	go func() {
		w := bufio.NewWriter(p.in)
		for _, c := range blobs {
			_, _ = w.WriteString(c.hash + "\n") // Flush reports any error
		}
		written <- w.Flush()
	}()
	res := make([]int64, len(blobs))
	for i, c := range blobs {
		line, err := p.out.ReadString('\n')
		if err != nil {
			b.close() // also releases the writer
			<-written
			return nil, fmt.Errorf("git cat-file stopped: %w: %s", err, strings.TrimSpace(p.stderr.String()))
		}
		id, n, err := parseSize(line)
		if err != nil || id != c.hash {
			b.close()
			<-written
			return nil, fmt.Errorf("unexpected output from git cat-file: %q", line)
		}
		res[i] = n
	}
	return res, <-written
}

func (b *batchSizer) close() {
	if b.p != nil {
		b.p.stop()
		b.p = nil
	}
}

// parseSize reads "<id> blob <size>", or "<id> missing" as size -1.
func parseSize(line string) (id string, n int64, err error) {
	f := strings.Fields(line)
	switch {
	case len(f) == 2 && f[1] == "missing":
		return f[0], -1, nil
	case len(f) == 3 && f[1] == "blob":
		n, err = strconv.ParseInt(f[2], 10, 64)
		return f[0], n, err
	}
	return "", 0, errors.New("not a blob")
}

// localSizer serves partial clones. Asking git about a missing blob can fetch
// it, so this lists the objects that are stored locally instead and treats
// all others as missing.
type localSizer struct {
	scan  *scan
	local map[oid]int64
}

func (l *localSizer) sizes(blobs []change) ([]int64, error) {
	if l.local == nil {
		if err := l.load(); err != nil {
			return nil, err
		}
	}
	res := make([]int64, len(blobs))
	for i, c := range blobs {
		n, ok := l.local[c.id]
		if !ok {
			n = -1
		}
		res[i] = n
	}
	return res, nil
}

func (l *localSizer) load() error {
	p, err := l.scan.start(false, "cat-file", "--batch-all-objects", "--unordered", sizeFormat)
	if err != nil {
		return err
	}
	local := map[oid]int64{}
	for {
		line, err := p.out.ReadString('\n')
		if err == io.EOF {
			break
		}
		if err != nil {
			p.stop()
			return err
		}
		hash, n, err := parseSize(line)
		if err != nil {
			continue // a commit, tree or tag
		}
		id, err := parseOID(hash)
		if err != nil {
			p.stop()
			return err
		}
		local[id] = n
		if len(local) > l.scan.opts.maxBlobs {
			p.stop()
			return errTooManyBlobs
		}
	}
	if err := p.wait(); err != nil {
		return err
	}
	l.local = local
	return nil
}

func (l *localSizer) close() {}
