package app

import (
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/shiuoei/stools/internal/cutoutpack"
	"github.com/shiuoei/stools/internal/cutoutproc"
	"github.com/shiuoei/stools/internal/desktop"
	"github.com/shiuoei/stools/internal/fileops"
	"github.com/shiuoei/stools/internal/tool/cutout"
)

func cutoutActions(main **mygo.Window) *desktop.CutoutActions {
	cache, _ := os.UserCacheDir()
	root := filepath.Join(cache, "STools", "cutout")
	exe, _ := os.Executable()
	bundle := filepath.Join(filepath.Dir(exe), cutoutpack.Bundle)
	var dev string
	if !mygo.App.IsPackaged() {
		dev = os.Getenv("STOOLS_CUTOUT_DIR")
		if filepath.IsAbs(dev) {
			root = filepath.Join(filepath.Dir(dev), "cutout-dev-cache")
		}
	}
	resolve := func(ctx context.Context) string {
		if installed := cutoutpack.Find(ctx, root); installed != "" {
			return installed
		}
		if dev != "" {
			if release, err := cutoutpack.Hold(ctx, dev); err == nil {
				release()
				return dev
			}
		}
		return ""
	}
	probe := func(ctx context.Context, dir string) error {
		_, e := cutoutproc.Local(ctx, dir, 1, make([]float32, 3*320*320))
		return e
	}
	return &desktop.CutoutActions{
		OpenURL: mygo.Shell.OpenExternal,
		Manage: func(ctx context.Context, op desktop.ComponentAction, progress cutoutpack.Progress) (cutoutpack.Status, error) {
			var err error
			switch op {
			case desktop.CheckComponent:
				if dir := resolve(ctx); dir == "" || probe(ctx, dir) != nil {
					err = cutoutpack.ErrProbe
				}
			case desktop.RemoveComponent:
				err = cutoutpack.Remove(ctx, root)
			case desktop.RollbackComponent:
				err = cutoutpack.Rollback(ctx, root, probe)
			case desktop.DownloadComponent, desktop.ImportComponent, desktop.RepairComponent:
				var path string
				if op == desktop.ImportComponent {
					paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: *main, Title: "导入离线抠图组件", Filters: []mygo.FileFilter{{Name: "抠图组件 ZIP", Extensions: []string{"zip"}}}})
					if e != nil {
						return cutoutpack.Status{}, errors.New("无法打开离线组件")
					}
					if len(paths) == 0 {
						return cutoutpack.Status{}, context.Canceled
					}
					path = paths[0]
				} else if op == desktop.RepairComponent {
					if st, e := os.Lstat(bundle); e == nil && st.Mode().IsRegular() {
						path = bundle
					} else {
						return cutoutpack.Status{}, errors.New("随附离线包不可用，请导入其他包或选择下载")
					}
				}
				_, err = cutoutpack.Prepare(ctx, root, path, progress, probe)
			}
			switch err {
			case nil, cutoutpack.ErrBusy, cutoutpack.ErrSpace, cutoutpack.ErrProbe, cutoutpack.ErrPreserved:
			default:
				if op == desktop.ImportComponent {
					err = errors.New("离线包无效或无法安装，请选择完整的 cutout-u2netp.zip")
				} else if op == desktop.RemoveComponent || op == desktop.RollbackComponent {
					err = errors.New("组件操作失败，请检查占用或权限")
				} else {
					err = errors.New("组件安装失败，请重试以继续下载，或导入离线包")
				}
			}
			state := cutoutpack.Inspect(ctx, root)
			if !state.Ready && dev != "" {
				if release, e := cutoutpack.Hold(ctx, dev); e == nil {
					release()
					state.Development = true
				}
			}
			if st, e := os.Lstat(bundle); e == nil && st.Mode().IsRegular() {
				state.Bundled = true
			}
			return state, err
		},
		ReadClipboard: mygo.Clipboard.ReadImage, WriteClipboard: mygo.Clipboard.WriteImage,
		Pick: func() (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: *main, Title: "选择图片", Filters: []mygo.FileFilter{{Name: "图片", Extensions: []string{"png", "jpg", "jpeg", "bmp", "webp"}}}})
			if err != nil {
				return "", errors.New("无法选择图片")
			}
			if len(paths) == 0 {
				return "", context.Canceled
			}
			return paths[0], nil
		},
		Infer: func(ctx context.Context, id uint64, src *image.NRGBA, progress cutoutpack.Progress) (*image.Gray, error) {
			progress("正在检查本地组件", 0, 0)
			dir := resolve(ctx)
			if dir == "" && filepath.IsAbs(bundle) {
				if st, err := os.Lstat(bundle); err == nil && st.Mode().IsRegular() {
					var err error
					dir, err = cutoutpack.Prepare(ctx, root, bundle, progress, probe)
					if err == cutoutpack.ErrProbe || err == cutoutpack.ErrSpace || err == cutoutpack.ErrBusy {
						return nil, err
					}
				}
			}
			if dir == "" {
				return nil, desktop.ErrCutoutMissing
			}
			progress("正在本机识别主体", 0, 0)
			return runCutout(ctx, dir, id, src)
		},
		Save: func(ctx context.Context, img *image.NRGBA, name string, jpg bool) error {
			kind, ext := "PNG", "png"
			exts := []string{ext}
			if jpg {
				kind, ext = "JPEG", "jpg"
				exts = []string{"jpg", "jpeg"}
			}
			path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: *main, Title: "另存为 " + kind, DefaultPath: name + "." + ext, Filters: []mygo.FileFilter{{Name: kind + " 图片", Extensions: exts}}})
			if err != nil {
				return errors.New("无法选择保存位置")
			}
			if path == "" {
				return context.Canceled
			}
			if filepath.Ext(path) == "" {
				path += "." + ext
			}
			if !strings.EqualFold(filepath.Ext(path), "."+ext) && !(jpg && strings.EqualFold(filepath.Ext(path), ".jpeg")) {
				return errors.New("请选择 " + kind + " 格式")
			}
			err = fileops.WriteExclusive(ctx, path, func(w io.Writer) error {
				if jpg {
					return jpeg.Encode(w, img, &jpeg.Options{Quality: 95})
				}
				return png.Encode(w, img)
			})
			if err != nil && ctx.Err() == nil {
				return errors.New("保存失败，请使用可写目录和未占用的新文件名")
			}
			return err
		},
	}
}

func runCutout(ctx context.Context, dir string, id uint64, src *image.NRGBA) (*image.Gray, error) {
	input, err := cutout.Input(ctx, src, cutout.U2NetP)
	if err != nil {
		return nil, err
	}
	values, err := cutoutproc.Local(ctx, dir, id, input)
	if err != nil {
		return nil, errors.New("本地推理失败，请检查组件和 VC++ 运行库")
	}
	return cutout.Mask(ctx, cutout.U2NetP, values, src.Bounds().Size())
}
