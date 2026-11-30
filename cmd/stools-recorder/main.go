// Command stools-recorder is the isolated recording engine. Content and paths
// travel through bounded pipes, never command-line arguments or logs.
package main

import (
	"context"
	"os"

	"github.com/shiuoei/stools/internal/screen/recording/winrec"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

func main() { os.Exit(serve()) }

func serve() (code int) {
	// A panic must not print a payload or stack containing captured data.
	defer func() {
		if recover() != nil {
			_ = recorder.WriteMessage(os.Stdout, recorder.Message{Event: &recorder.Event{State: "failed", Code: "engine_panic"}})
			code = 1
		}
	}()
	if len(os.Args) != 1 {
		return 2
	}
	first, err := recorder.ReadMessage(os.Stdin)
	if err != nil || (first.Command != "prepare" && first.Command != "test-audio" && first.Command != "recover") || first.Config == nil || first.Event != nil {
		return 2
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requests := make(chan bool, 1)
	go func() {
		for {
			m, err := recorder.ReadMessage(os.Stdin)
			if err != nil || m.Command == "stop" {
				cancel()
				return
			}
			if first.Command == "prepare" && m.Config == nil && m.Event == nil && (m.Command == "pause" || m.Command == "resume") {
				recorder.QueuePause(requests, m.Command == "pause")
				continue
			}
			// Any unexpected command terminates this single-use session.
			cancel()
			return
		}
	}()
	emit := func(e recorder.Event) {
		if recorder.WriteMessage(os.Stdout, recorder.Message{Event: &e}) != nil {
			cancel()
		}
	}
	if first.Command == "recover" {
		err = winrec.Recover(ctx, *first.Config, emit)
	} else if first.Command == "test-audio" {
		err = winrec.TestAudio(ctx, *first.Config, emit)
	} else {
		err = winrec.RunControlled(ctx, *first.Config, requests, emit)
	}
	if err != nil {
		_ = recorder.WriteMessage(os.Stdout, recorder.Message{Event: &recorder.Event{State: "failed", Code: err.Error()}})
		return 1
	}
	return 0
}
