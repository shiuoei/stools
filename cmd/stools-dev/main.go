// stools-dev keeps the isolated MyGo development project current with the source.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"time"

	"github.com/shiuoei/stools/internal/devsync"
)

func main() {
	root := flag.String("root", "", "original project directory")
	stage := flag.String("stage", "", "owned isolated source directory")
	goBinary := flag.String("go", "", "pinned Go executable")
	background := flag.Bool("background", false, "keep the development app in the background")
	flag.Parse()
	if err := run(*root, *stage, *goBinary, *background); err != nil {
		fmt.Fprintln(os.Stderr, "Development stopped:", err)
		os.Exit(1)
	}
}

func run(root, stage, goBinary string, background bool) error {
	if root == "" || stage == "" || goBinary == "" {
		return errors.New("root, stage and go are required")
	}
	mirror, err := devsync.New(root, stage)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := mirror.Sync(ctx); err != nil {
		return err
	}
	args := []string{"tool", "mygo", "dev"}
	if background {
		args = append(args, "-background")
	}
	args = append(args, stage)
	cmd := exec.CommandContext(ctx, goBinary, args...)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = root, os.Stdin, os.Stdout, os.Stderr
	cmd.Cancel = func() error {
		// The console interrupt also reaches MyGo. Give it time to close the
		// app before stopping the supervised process tree if it is still alive.
		time.Sleep(3 * time.Second)
		return stopProcess(cmd.Process)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	watchDone := make(chan error, 1)
	go func() {
		err := mirror.Run(ctx, 300*time.Millisecond)
		watchDone <- err
		if err != nil {
			cancel()
		}
	}()
	err = cmd.Wait()
	wasCanceled := ctx.Err() != nil
	cancel()
	watchErr := <-watchDone
	if watchErr != nil && !errors.Is(watchErr, context.Canceled) {
		return watchErr
	}
	if wasCanceled {
		return nil
	}
	return err
}
