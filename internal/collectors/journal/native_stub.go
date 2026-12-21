//go:build !linux || !cgo

package journal

import (
	"fmt"
	"time"
)

type Native struct{}

func NewNative() *Native { return &Native{} }

func (n *Native) Open() error {
	return fmt.Errorf("journal support requires linux with cgo and libsystemd")
}
func (n *Native) SeekCursor(string) error         { return fmt.Errorf("journal unavailable") }
func (n *Native) SeekTail() error                 { return fmt.Errorf("journal unavailable") }
func (n *Native) TestCursor(string) (bool, error) { return false, fmt.Errorf("journal unavailable") }
func (n *Native) Next() (bool, error)             { return false, fmt.Errorf("journal unavailable") }
func (n *Native) Current() (Entry, error)         { return Entry{}, fmt.Errorf("journal unavailable") }
func (n *Native) Wait(time.Duration) error        { return fmt.Errorf("journal unavailable") }
func (n *Native) Close() error                    { return nil }
func Available() bool                             { return false }
