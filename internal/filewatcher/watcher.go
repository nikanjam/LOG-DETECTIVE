package filewatcher

import (
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// Watcher watches directories. Inotify is an optimization. Periodic
// reconciliation remains the source of truth if events are missed.
type Watcher struct {
	fd      int
	mu      sync.Mutex
	watches map[string]int
	byWD    map[int]string
	closed  bool
}

func New() (*Watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	return &Watcher{fd: fd, watches: map[string]int{}, byWD: map[int]string{}}, nil
}

func (w *Watcher) AddDir(dir string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	dir = filepath.Clean(dir)
	if _, ok := w.watches[dir]; ok {
		return nil
	}
	wd, err := unix.InotifyAddWatch(w.fd, dir, unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_MOVED_FROM|unix.IN_DELETE|unix.IN_MODIFY|unix.IN_ATTRIB|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF)
	if err != nil {
		return err
	}
	w.watches[dir] = wd
	w.byWD[wd] = dir
	return nil
}

func (w *Watcher) RemoveDir(dir string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	dir = filepath.Clean(dir)
	wd, ok := w.watches[dir]
	if !ok {
		return nil
	}
	_, err := unix.InotifyRmWatch(w.fd, uint32(wd))
	delete(w.watches, dir)
	delete(w.byWD, wd)
	return err
}

type Event struct {
	Overflow bool
	Name     string
	Mask     uint32
	Dir      string
}

func (w *Watcher) Poll() ([]Event, error) {
	var events []Event
	buf := make([]byte, 16<<10)
	for {
		n, err := unix.Read(w.fd, buf)
		if err != nil {
			if err == unix.EAGAIN || err == unix.EWOULDBLOCK {
				return events, nil
			}
			return events, err
		}
		if n == 0 {
			return events, nil
		}
		offset := 0
		for offset+unix.SizeofInotifyEvent <= n {
			raw := (*unix.InotifyEvent)(unsafePointer(&buf[offset]))
			nameLen := int(raw.Len)
			ev := Event{Mask: raw.Mask}
			if raw.Mask&unix.IN_Q_OVERFLOW != 0 {
				ev.Overflow = true
			}
			w.mu.Lock()
			ev.Dir = w.byWD[int(raw.Wd)]
			w.mu.Unlock()
			nameStart := offset + unix.SizeofInotifyEvent
			if nameLen > 0 && nameStart+nameLen <= n {
				ev.Name = cString(buf[nameStart : nameStart+nameLen])
			}
			events = append(events, ev)
			if raw.Mask&(unix.IN_DELETE_SELF|unix.IN_IGNORED|unix.IN_MOVE_SELF) != 0 && ev.Dir != "" {
				_ = w.RemoveDir(ev.Dir)
			}
			offset += unix.SizeofInotifyEvent + nameLen
		}
		if n < len(buf) {
			// A short read can still leave more events. Loop until EAGAIN.
			continue
		}
	}
}

func (w *Watcher) ReconcileDirs(dirs []string) {
	want := map[string]bool{}
	for _, dir := range dirs {
		want[filepath.Clean(dir)] = true
		if _, err := os.Stat(dir); err == nil {
			_ = w.AddDir(dir)
		}
	}
	w.mu.Lock()
	var stale []string
	for dir := range w.watches {
		if !want[dir] {
			stale = append(stale, dir)
		}
	}
	w.mu.Unlock()
	for _, dir := range stale {
		_ = w.RemoveDir(dir)
	}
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

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
