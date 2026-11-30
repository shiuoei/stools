package app

import (
	"context"
	"os"

	"github.com/egoist/mygo"
	"github.com/shiuoei/stools/internal/fileops"
	"github.com/shiuoei/stools/internal/screen/recording"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

func (b *recorderController) recoverRecording(ctx context.Context, progress func(recorder.Event), done func(recorder.Event, error)) {
	if b.closed {
		return
	}
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: b.main, Title: "选择异常结束的分片 MP4 录像", DefaultPath: os.TempDir(), Filters: []mygo.FileFilter{{Name: "MP4 录像", Extensions: []string{"mp4"}}}})
		var result recorder.Event
		if err == nil && len(paths) > 0 && ctx.Err() == nil {
			var spool *fileops.Recording
			spool, err = fileops.NewRecording()
			if err == nil {
				exe, e := recorderExecutable()
				err = e
				if err == nil {
					err = (recording.Engine{Executable: exe}).Recover(ctx, recorder.Config{RecoverSource: paths[0], Output: spool.Path()}, func(event recorder.Event) {
						result = event
						if event.State == "recovering" {
							b.main.Update(func() {
								if !b.closed && ctx.Err() == nil {
									progress(event)
								}
							})
						}
					})
				}
				spool.Seal()
				if err != nil || ctx.Err() != nil {
					spool.Discard()
				} else {
					b.tempMu.Lock()
					old := b.temporary
					b.temporary = spool
					b.tempMu.Unlock()
					if old != nil {
						old.Discard()
					}
				}
			}
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		b.main.Update(func() {
			if !b.closed {
				if err != nil || result.Path == "" {
					b.quitting = false
				}
				done(result, err)
				b.maybeQuit()
			}
		})
	}()
}
