//go:build linux && cgo

package journal

/*
#cgo LDFLAGS: -lsystemd
#include <stdlib.h>
#include <systemd/sd-journal.h>

static int journal_get_field(sd_journal *j, const char *field, char **out, size_t *len) {
	const void *data = NULL;
	size_t length = 0;
	int r = sd_journal_get_data(j, field, &data, &length);
	if (r < 0) {
		return r;
	}
	*out = (char *)data;
	*len = length;
	return 0;
}
*/
import "C"

import (
	"fmt"
	"runtime"
	"time"
	"unsafe"
)

type Native struct {
	j *C.sd_journal
}

func NewNative() *Native { return &Native{} }

func (n *Native) Open() error {
	runtime.LockOSThread()
	var j *C.sd_journal
	r := C.sd_journal_open(&j, C.SD_JOURNAL_LOCAL_ONLY)
	if r < 0 {
		runtime.UnlockOSThread()
		return fmt.Errorf("sd_journal_open: %d", int(r))
	}
	n.j = j
	return nil
}

func (n *Native) SeekCursor(cursor string) error {
	c := C.CString(cursor)
	defer C.free(unsafe.Pointer(c))
	if r := C.sd_journal_seek_cursor(n.j, c); r < 0 {
		return fmt.Errorf("sd_journal_seek_cursor: %d", int(r))
	}
	return nil
}

func (n *Native) Next() (bool, error) {
	r := C.sd_journal_next(n.j)
	if r < 0 {
		return false, fmt.Errorf("sd_journal_next: %d", int(r))
	}
	return r > 0, nil
}

func (n *Native) Current() (Entry, error) {
	var cursor *C.char
	if r := C.sd_journal_get_cursor(n.j, &cursor); r < 0 {
		return Entry{}, fmt.Errorf("sd_journal_get_cursor: %d", int(r))
	}
	defer C.free(unsafe.Pointer(cursor))
	msg := field(n.j, "MESSAGE")
	return Entry{
		Cursor:    C.GoString(cursor),
		Message:   trimField(msg, "MESSAGE"),
		BootID:    trimField(field(n.j, "_BOOT_ID"), "_BOOT_ID"),
		Transport: trimField(field(n.j, "_TRANSPORT"), "_TRANSPORT"),
		Unit:      trimField(field(n.j, "_SYSTEMD_UNIT"), "_SYSTEMD_UNIT"),
		Priority:  trimField(field(n.j, "PRIORITY"), "PRIORITY"),
		Realtime:  time.Now().UTC(),
	}, nil
}

func (n *Native) Wait(timeout time.Duration) error {
	r := C.sd_journal_wait(n.j, C.uint64_t(timeout.Microseconds()))
	if r < 0 {
		return fmt.Errorf("sd_journal_wait: %d", int(r))
	}
	return nil
}

func (n *Native) Close() error {
	if n.j != nil {
		C.sd_journal_close(n.j)
		n.j = nil
		runtime.UnlockOSThread()
	}
	return nil
}

func field(j *C.sd_journal, name string) string {
	c := C.CString(name)
	defer C.free(unsafe.Pointer(c))
	var data *C.char
	var length C.size_t
	if r := C.journal_get_field(j, c, &data, &length); r < 0 {
		return ""
	}
	return C.GoStringN(data, C.int(length))
}

func trimField(value, key string) string {
	prefix := key + "="
	if len(value) >= len(prefix) && value[:len(prefix)] == prefix {
		return value[len(prefix):]
	}
	return value
}

func Available() bool { return true }
