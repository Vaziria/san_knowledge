package san_awake

import (
	"syscall"
	"testing"
	"unsafe"
)

// TestHoldWindows checks that Windows reports the system as required while
// held. After release it may still be, if another program holds it too, so
// only the held state is checked.
func TestHoldWindows(t *testing.T) {
	callNtPowerInformation := syscall.NewLazyDLL("powrprof.dll").NewProc("CallNtPowerInformation")
	if callNtPowerInformation.Find() != nil {
		t.Skip("no CallNtPowerInformation")
	}
	state := func() uint32 {
		const systemExecutionState = 16
		var s uint32
		if r, _, _ := callNtPowerInformation.Call(systemExecutionState, 0, 0, uintptr(unsafe.Pointer(&s)), 4); r != 0 {
			t.Fatalf("CallNtPowerInformation: status 0x%x", r)
		}
		return s
	}
	release, err := Hold("san_awake test")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if s := state(); s&esSystemRequired == 0 {
		t.Errorf("system execution state 0x%08x while held, want ES_SYSTEM_REQUIRED", s)
	}
}
