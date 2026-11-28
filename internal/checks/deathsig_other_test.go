//go:build !windows && !linux

package checks

import (
	"reflect"
	"syscall"
	"testing"
)

// Off Linux there is no parent-death signal: setDeathSignal leaves the start
// attributes exactly as the process group setup made them.
func TestDeathSignalIsANoOpOffLinux(t *testing.T) {
	attr := &syscall.SysProcAttr{Setpgid: true}
	before := *attr
	setDeathSignal(attr)
	if !reflect.DeepEqual(*attr, before) {
		t.Fatalf("setDeathSignal changed the start attributes: %+v, was %+v", *attr, before)
	}
}
