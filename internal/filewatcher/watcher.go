package filewatcher

import (
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// Watcher watches directories. Correctness still depends on periodic reconciliation.
type Watcher struct {
	fd      int
	mu      sync.Mutex
	watches map[string]int
	closed  bool
}

func New() (*Watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	return &Watcher{fd: fd, watches: map[string]int{}}, nil
}

func (w *Watcher) AddDir(dir string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	dir = filepath.Clean(dir)
	if _, ok := w.watches[dir]; ok {
		return nil
	}
	wd, err := unix.InotifyAddWatch(w.fd, dir, unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_MOVED_FROM|unix.IN_DELETE|unix.IN_MODIFY|unix.IN_ATTRIB)
	if err != nil {
		return err
	}
	w.watches[dir] = wd
	return nil
}

type Event struct {
	Overflow bool
}

func (w *Watcher) Poll() ([]Event, error) {
	buf := make([]byte, 4096)
	n, err := unix.Read(w.fd, buf)
	if err != nil {
		if err == unix.EAGAIN || err == unix.EWOULDBLOCK {
			return nil, nil
		}
		return nil, err
	}
	var events []Event
	offset := 0
	for offset+unix.SizeofInotifyEvent <= n {
		raw := (*unix.InotifyEvent)(unsafePointer(&buf[offset]))
		nameLen := int(raw.Len)
		if raw.Mask&unix.IN_Q_OVERFLOW != 0 {
			events = append(events, Event{Overflow: true})
		} else {
			events = append(events, Event{})
		}
		offset += unix.SizeofInotifyEvent + nameLen
	}
	return events, nil
}

func (w *Watcher) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	return unix.Close(w.fd)
}
