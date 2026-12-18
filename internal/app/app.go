// Package app is the composition root: it wires concrete services and owns shutdown.
package app

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/desktop"
	"github.com/shiuoei/stools/internal/logging"
	"github.com/shiuoei/stools/internal/settings"
	"github.com/shiuoei/stools/internal/task"
	"github.com/shiuoei/stools/internal/tool"
	"github.com/shiuoei/stools/internal/tool/jsonfmt"
)

// Run must be called directly on main's goroutine for the native event loop.
func Run() error {
	if !mygo.App.IsPackaged() {
		mygo.App.SetName("STools Dev")
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	mygo.Use(native.New(nativeUpdaterOptions()))
	dataDir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return fmt.Errorf("resolve data directory: %w", err)
	}
	logDir, err := mygo.App.Path(mygo.PathLogs)
	if err != nil {
		return fmt.Errorf("resolve log directory: %w", err)
	}
	logger, logs, err := logging.Open(logDir)
	if err != nil {
		return fmt.Errorf("open logs: %w", err)
	}
	defer logs.Close()
	slog.SetDefault(logger)
	logger.Info("application_start", "go", runtime.Version(), "version", mygo.App.Version())
	store := settings.Store{Path: filepath.Join(dataDir, "settings.json")}
	prefs, loadErr := store.Load()
	notice := ""
	if loadErr != nil {
		logger.Warn("settings_load_failed")
		notice = "原有设置无法读取，已临时使用默认外观；选择主题后可重新保存。"
	}
	registry, err := tool.NewRegistry(jsonfmt.Tool{})
	if err != nil {
		return err
	}
	runner := &task.Runner{}
	defer runner.Wait()
	defer runner.Close()
	var win *mygo.Window
	var shell *desktop.Shell
	var captures *captureController
	var directories *directoryController
	var ports *portController
	var custom *customsController
	var records *recorderController
	var startup *startupController
	var updates *updateController
	var lifecycle *lifecycleController
	defer func() {
		if lifecycle != nil && lifecycle.tray != nil {
			lifecycle.tray.workers.Wait()
		}
		if startup != nil {
			startup.workers.Wait()
		}
		if shell != nil {
			shell.WaitDirectory()
			shell.WaitPorts()
			shell.WaitCustoms()
			shell.WaitRecording()
			shell.WaitCutout()
		}
		if directories != nil {
			directories.workers.Wait()
		}
		if ports != nil {
			ports.workers.Wait()
		}
		if custom != nil {
			custom.workers.Wait()
		}
		if records != nil {
			records.workers.Wait()
			records.releaseTemporary()
		}
	}()
	defer func() {
		if captures != nil {
			captures.workers.Wait()
			captures.ocr.Close()
		}
	}()
	version := mygo.App.Version()
	if version == "" {
		version = "开发版"
	}
	type saveRequest struct {
		prefs settings.Preferences
		done  []func(error)
	}
	saves := make(chan saveRequest, 1)
	var saveWG sync.WaitGroup
	saveWG.Add(1)
	go func() {
		defer saveWG.Done()
		for req := range saves {
			err := store.Save(req.prefs)
			if err != nil {
				logger.Error("settings_save_failed")
			}
			if win != nil {
				win.Update(func() {
					for _, done := range req.done {
						done(err)
					}
				})
			}
		}
	}()
	defer func() { close(saves); saveWG.Wait() }()
	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		if lifecycle != nil {
			lifecycle.showMain()
		}
	})
	mygo.App.OnActivate(func(_ bool) {
		if lifecycle != nil {
			lifecycle.showMain()
		}
	})
	mygo.App.OnWindowAllClosed(func() { mygo.App.Quit() })
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if lifecycle != nil && !lifecycle.permitQuit(e) {
			return
		}
		if lifecycle != nil && lifecycle.tray != nil {
			lifecycle.tray.close()
		}
		if records != nil {
			records.close()
		}
		if updates != nil {
			updates.close()
		}
		if custom != nil {
			custom.close()
		}
		if ports != nil {
			ports.close()
		}
		if directories != nil {
			directories.close()
		}
		if captures != nil {
			captures.close()
		}
		if shell != nil {
			shell.Close()
		}
	})
	mygo.App.OnQuitCanceled(func() {
		if lifecycle != nil {
			lifecycle.visibility.quitting = false
		}
	})
	mygo.App.WhenReady(func() {
		captureActions := &desktop.CaptureActions{}
		directoryActions := &desktop.DirectoryActions{}
		portActions := &desktop.PortActions{}
		recordActions := &desktop.RecorderActions{}
		startupActions := &desktop.StartupActions{}
		updateActions := &desktop.UpdateActions{}
		windowActions := &desktop.WindowActions{}
		downloadDirectory, _ := mygo.App.Path(mygo.PathDownloads)
		customActions := &desktop.CustomsActions{Downloads: downloadDirectory}
		cutout := cutoutActions(&win)
		catalog := append(tool.Entries(registry), tool.CutoutEntry())
		shell = desktop.New(desktop.Dependencies{
			Registry: registry, Catalog: catalog, Runner: runner, Logger: logger, Preferences: prefs,
			Cutout:  cutout,
			DataDir: dataDir, LogDir: logDir, Version: version, StartupNotice: notice,
			Capture:   captureActions,
			Directory: directoryActions,
			Ports:     portActions,
			Customs:   customActions,
			Recorder:  recordActions,
			Startup:   startupActions,
			Updates:   updateActions,
			Window:    windowActions,
			FilesSettled: func() {
				if lifecycle != nil {
					lifecycle.filesSettled()
				}
			},
			Dispatch: func(fn func()) { win.Update(fn) },
			OpenPath: mygo.Shell.OpenPath,
			SavePreferences: func(p settings.Preferences, done func(error)) {
				req := saveRequest{p.Clone(), []func(error){done}}
				// Coalesce rapid theme changes; the most recent choice is saved last.
				select {
				case saves <- req:
				default:
					select {
					case prior := <-saves:
						// The newer snapshot includes prior preference changes.
						// Preserve their observers when coalescing disk writes.
						req.done = append(prior.done, req.done...)
					default:
					}
					saves <- req
				}
			},
		})
		loginHidden := loadErr == nil && prefs.Window.CloseAction == "tray" && prefs.Window.HideOnLogin && mygo.App.WasOpenedAtLogin()
		win = mygo.NewWindow(mygo.WindowOptions{
			Title: "STools", Width: 1280, Height: 800, MinWidth: 1100, MinHeight: 720,
			StateKey: "main", Content: ui.View(shell.View), Hidden: loginHidden,
		})
		lifecycle = &lifecycleController{main: win, shell: shell, prefs: prefs.Window, visibility: visibilityIntent{hidden: loginHidden}}
		*windowActions = desktop.WindowActions{
			TrayAvailable: func() bool { return lifecycle.tray != nil && lifecycle.tray.available() },
			Changed:       func(p settings.WindowPreferences) { lifecycle.prefs = p },
			Quit:          lifecycle.requestQuit,
		}
		win.OnClosed(shell.Close)
		updates = newUpdateController(win)
		*updateActions = *updates.actions()
		win.OnClosed(updates.close)
		startup = &startupController{main: win}
		*startupActions = *startup.actions()
		records = &recorderController{main: win, lifecycle: lifecycle, needsAttention: shell.RecordingNeedsAttention, isRunning: shell.RecordingActive, requestSave: shell.RequestRecordingSave, requestStop: shell.StopRecording, togglePause: shell.ToggleRecordingPause}
		lifecycle.records = records
		*recordActions = *records.actions()
		win.OnClose(lifecycle.beforeClose)
		win.OnFocus(func() {
			shell.RefreshStartup()
			if shell.CustomsKeyboardActive() {
				shell.PauseCustoms()
			}
		})
		custom = newCustomsController(win)
		custom.lifecycle = lifecycle
		*customActions = *custom.actions()
		directories = newDirectoryController(win)
		*directoryActions = *directories.actions(dataDir, logDir)
		ports = newPortController(win)
		*portActions = *ports.actions()
		captures = newCaptureController(win, func() {
			if lifecycle.pendingQuit || lifecycle.visibility.quitting {
				return
			}
			shell.PauseCustoms()
			shell.StartCapture(0*time.Second, "edit")
		})
		captures.lifecycle = lifecycle
		*captureActions = *captures.actions()
		if err := captures.setHotkey(prefs.Capture.GlobalShortcut); err != nil {
			shell.SetCaptureStatus("全局截图快捷键被占用，可在截图设置中更换；区域截图按钮仍可用")
			if loginHidden {
				lifecycle.showMain()
				shell.SetWindowNotice("全局截图快捷键被占用，请在截图设置中更换；托盘区域截图仍可用。")
			}
		}
		win.OnClosed(func() {
			lifecycle.visibility.quitting = true
			if lifecycle.tray != nil {
				lifecycle.tray.close()
			}
			records.close()
			captures.close()
			directories.close()
			ports.close()
			custom.close()
			mygo.App.Quit()
		})
		lifecycle.tray = newTrayController(lifecycle, logger)
	})
	err = mygo.App.Run()
	logger.Info("application_stop")
	return err
}
