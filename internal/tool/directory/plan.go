// Package directory implements file grouping and its auxiliary operations.
// Plans and results are session data; callers must not log or persist them.
package directory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

const MaxEntries = 100_000

type Options struct {
	PerFolder int
	Move      bool
}

type Progress struct {
	Stage       string
	Done, Total int
	Bytes       int64
}

type Row struct {
	Name, Target, Status, Detail string
	Size                         int64
}

type item struct {
	row  Row
	info os.FileInfo
}

// Plan is immutable after construction. Accessors never expose its storage.
type Plan struct {
	dir                  string
	rootInfo             os.FileInfo
	items                []item
	options              Options
	clear                bool
	files, dirs, ignored int
	bytes                int64
}

func (p *Plan) Directory() string { return p.dir }
func (p *Plan) Count() int        { return len(p.items) }
func (p *Plan) Files() int        { return p.files }
func (p *Plan) Dirs() int         { return p.dirs }
func (p *Plan) Ignored() int      { return p.ignored }
func (p *Plan) Bytes() int64      { return p.bytes }
func (p *Plan) IsClear() bool     { return p.clear }
func (p *Plan) Move() bool        { return p.options.Move }
func (p *Plan) Row(i int) Row     { return p.items[i].row }
func (p *Plan) Groups() int {
	if p.clear || p.files == 0 {
		return 0
	}
	return (p.files-1)/p.options.PerFolder + 1
}

func NormalizePath(input string) (string, error) {
	input = strings.TrimSpace(input)
	if len(input) >= 2 && input[0] == '"' && input[len(input)-1] == '"' {
		input = input[1 : len(input)-1]
	}
	if input == "" {
		return "", errors.New("请先选择目录")
	}
	abs, err := filepath.Abs(input)
	if err != nil {
		return "", errors.New("目录路径无效")
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", errors.New("无法访问目录，请检查路径和权限")
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", errors.New("请选择有效的文件夹")
	}
	return filepath.Clean(abs), nil
}

// InputDirectory maps one dropped file to its parent, never silently chooses
// one of several unrelated directories.
func InputDirectory(paths []string) (string, error) {
	var dirs []string
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return "", errors.New("无法读取拖入的路径")
		}
		if !info.IsDir() {
			path = filepath.Dir(path)
		}
		dir, err := NormalizePath(path)
		if err != nil {
			return "", err
		}
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) != 1 {
		return "", errors.New("请一次选择一个目录，或同一目录中的文件")
	}
	return dirs[0], nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ClearGuard checks resolved targets. Protected trees are supplied explicitly
// by the composition root, not inferred from a user's file contents.
func ClearGuard(dir string, protected []string) error {
	resolved, err := NormalizePath(dir)
	if err != nil {
		return err
	}
	if samePath(filepath.Dir(resolved), resolved) {
		return errors.New("不能清空磁盘或共享根目录")
	}
	if home, e := os.UserHomeDir(); e == nil {
		if actual, e := filepath.EvalSymlinks(home); e == nil && samePath(actual, resolved) {
			return errors.New("不能清空用户主目录")
		}
	}
	for _, path := range protected {
		actual, e := filepath.EvalSymlinks(path)
		if e != nil {
			continue
		}
		if within(actual, resolved) || within(resolved, actual) {
			return errors.New("该目录包含系统或 STools 运行数据，不能清空")
		}
	}
	return nil
}

func BuildSplit(ctx context.Context, dir string, options Options, progress func(Progress)) (*Plan, error) {
	if options.PerFolder < 1 || options.PerFolder > 1_000_000 {
		return nil, errors.New("每组数量应为 1 到 1000000 的整数")
	}
	return scan(ctx, dir, options, false, nil, progress)
}

func BuildClear(ctx context.Context, dir string, protected []string, progress func(Progress)) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ClearGuard(dir, protected); err != nil {
		return nil, err
	}
	return scan(ctx, dir, Options{}, true, protected, progress)
}

func scan(ctx context.Context, dir string, options Options, clear bool, protected []string, progress func(Progress)) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := NormalizePath(dir)
	if err != nil {
		return nil, err
	}
	if clear {
		if err := ClearGuard(dir, protected); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("无法打开目录")
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	p := &Plan{dir: dir, rootInfo: info, options: options, clear: clear}
	visited := 0
	var walk func(string, int) error
	walk = func(rel string, depth int) error {
		if depth > 256 {
			return errors.New("目录层级过深，请缩小处理范围")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := root.Open(rel)
		if err != nil {
			return errors.New("部分目录无法访问，未生成可执行预览")
		}
		defer f.Close()
		for {
			entries, readErr := f.ReadDir(256)
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				visited++
				if visited > MaxEntries {
					return errors.New("目录超过 100000 项，请缩小处理范围")
				}
				name := filepath.Join(rel, entry.Name())
				st, e := root.Lstat(name)
				if e != nil {
					return errors.New("部分项目无法读取，请重新生成预览")
				}
				r := Row{Name: name, Size: st.Size(), Status: "待处理"}
				if isLink(st) || crossesVolume(p.rootInfo, st) || (!st.IsDir() && !st.Mode().IsRegular()) {
					r.Status, r.Detail = "跳过", "链接、挂载边界或特殊文件，不跟随处理"
					p.ignored++
					p.items = append(p.items, item{r, st})
				} else if st.IsDir() {
					p.dirs++
					if clear {
						if e := walk(name, depth+1); e != nil {
							return e
						}
						p.items = append(p.items, item{r, st}) // postorder: empty dirs only
					}
				} else {
					p.files++
					p.bytes += st.Size()
					p.items = append(p.items, item{r, st})
				}
				if progress != nil {
					progress(Progress{Stage: "扫描目录", Done: visited, Total: -1})
				}
			}
			if readErr == io.EOF {
				return nil
			}
			if readErr != nil {
				return errors.New("读取目录失败，未生成可执行预览")
			}
		}
	}
	if err := walk(".", 0); err != nil {
		return nil, err
	}
	if !clear {
		c := collate.New(language.SimplifiedChinese, collate.Numeric)
		slices.SortStableFunc(p.items, func(a, b item) int {
			if n := c.CompareString(a.row.Name, b.row.Name); n != 0 {
				return n
			}
			return strings.Compare(a.row.Name, b.row.Name)
		})
		index := 0
		for i := range p.items {
			it := &p.items[i]
			if !it.info.Mode().IsRegular() || isLink(it.info) {
				continue
			}
			it.row.Target = filepath.Join(fmt.Sprintf("part_%03d", index/options.PerFolder+1), filepath.Base(it.row.Name))
			index++
			group := filepath.Dir(it.row.Target)
			if st, e := root.Lstat(group); e == nil {
				if !st.IsDir() || isLink(st) {
					it.row.Status, it.row.Detail = "跳过", "分组目标不是普通目录"
					continue
				}
			} else if !errors.Is(e, os.ErrNotExist) {
				return nil, errors.New("无法检查分组目标")
			}
			if _, e := root.Lstat(it.row.Target); e == nil {
				it.row.Status, it.row.Detail = "跳过", "目标已存在，不覆盖"
			} else if !errors.Is(e, os.ErrNotExist) {
				return nil, errors.New("无法检查目标文件")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Plan) open() (*os.Root, error) {
	actual, err := NormalizePath(p.dir)
	if err != nil || !samePath(actual, p.dir) {
		return nil, errors.New("目录目标已变化，请重新预览")
	}
	root, err := os.OpenRoot(p.dir)
	if err != nil {
		return nil, err
	}
	st, err := root.Stat(".")
	if err != nil || !os.SameFile(p.rootInfo, st) {
		root.Close()
		return nil, errors.New("目录身份已变化，请重新预览")
	}
	return root, nil
}

func unchanged(root *os.Root, it item) error {
	st, err := root.Lstat(it.row.Name)
	if err != nil {
		return errors.New("源项目已不存在或无法访问")
	}
	if isLink(st) || !os.SameFile(it.info, st) || st.Mode().Type() != it.info.Mode().Type() {
		return errors.New("源项目已被替换，请重新预览")
	}
	if st.Mode().IsRegular() && (st.Size() != it.info.Size() || !st.ModTime().Equal(it.info.ModTime())) {
		return errors.New("源文件已修改，请重新预览")
	}
	return nil
}
