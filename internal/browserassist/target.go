// Package browserassist provides a bounded, foreground-checked browser driver.
package browserassist

type Target struct {
	Handle         uintptr
	PID            uint32
	Created        uint64
	Title, Process string
}
type Driver struct{ Target Target }
