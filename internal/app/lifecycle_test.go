package app

import (
	"github.com/egoist/mygo"
	"testing"
)

func TestTemporaryVisibilityCannotOverrideUserIntent(t *testing.T) {
	v := visibilityIntent{}
	capture := v.generation
	if !v.mayRestore(capture) {
		t.Fatal("foreground capture should restore main window")
	}
	v.choose(true)
	if v.mayRestore(capture) {
		t.Fatal("old capture reopened a window the user hid")
	}
	trayCapture := v.generation
	if v.mayRestore(trayCapture) {
		t.Fatal("tray capture should leave main window hidden")
	}
	v.choose(false)
	if v.mayRestore(trayCapture) {
		t.Fatal("old capture overrode a later foreground request")
	}
	current := v.generation
	v.quitting = true
	if v.mayRestore(current) {
		t.Fatal("workflow reopened a quitting window")
	}
}

func TestCanceledRecordingExitCannotResumeLater(t *testing.T) {
	life := &lifecycleController{pendingQuit: true, waitingFiles: true}
	records := &recorderController{lifecycle: life, quitting: true}
	records.cancelQuit()
	if records.quitting || life.pendingQuit || life.waitingFiles {
		t.Fatal("canceled save retained a pending exit")
	}
	// A later save completion must not call the native quit API.
	records.maybeQuit()
	life.filesSettled()
}

func TestDestroyedMainWindowCannotWaitForUIResults(t *testing.T) {
	life := &lifecycleController{visibility: visibilityIntent{quitting: true}}
	if !life.permitQuit(&mygo.QuitEvent{}) {
		t.Fatal("destroyed window prevented application shutdown")
	}
}
