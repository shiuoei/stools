package recorder

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
)

// RecoverablePrefix walks top-level ISO BMFF boxes without reading media data.
// Only initialized fragmented MP4s with complete moof+mdat pairs are accepted.
// Semantic media verification is performed by the isolated OS decoder later.
func RecoverablePrefix(ctx context.Context, r io.ReaderAt, size int64) (int64, error) {
	if size < 24 || size > 256<<30 {
		return 0, errors.New("文件大小无效或超过 256 GiB 恢复限制")
	}
	var offset, last int64
	ftyp, initialized, pending := false, false, false
	for boxes := 0; offset < size; boxes++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if boxes >= 1_000_000 {
			return 0, errors.New("录像分片数量超过限制")
		}
		n, header, kind, err := mp4Box(r, offset, size)
		if err != nil {
			break
		}
		switch kind {
		case "ftyp":
			if offset != 0 || ftyp {
				return 0, errors.New("录像文件头无效")
			}
			ftyp = true
		case "moov":
			if !ftyp || initialized || n > 16<<20 {
				return 0, errors.New("录像初始化信息无效")
			}
			for pos := offset + header; pos < offset+n; {
				length, _, child, e := mp4Box(r, pos, offset+n)
				if e != nil {
					return 0, errors.New("录像初始化信息不完整")
				}
				if child == "mvex" {
					initialized = true
				}
				pos += length
			}
		case "moof":
			if !initialized || pending {
				return 0, errors.New("分片结构无效")
			}
			pending = true
		case "mdat":
			if initialized && pending {
				last = offset + n
				pending = false
			}
		}
		offset += n
	}
	if !initialized {
		return 0, errors.New("文件缺少可恢复的分片索引；旧版普通 MP4 不能通过此方式重建")
	}
	if last == 0 {
		return 0, errors.New("没有找到已完整写入的视频片段，请保留原文件")
	}
	return last, nil
}

func mp4Box(r io.ReaderAt, offset, end int64) (length, header int64, kind string, err error) {
	if offset < 0 || end-offset < 8 {
		return 0, 0, "", io.ErrUnexpectedEOF
	}
	var b [16]byte
	if _, err = r.ReadAt(b[:8], offset); err != nil {
		return
	}
	header = 8
	length = int64(binary.BigEndian.Uint32(b[:4]))
	kind = string(b[4:8])
	if length == 1 {
		if end-offset < 16 {
			err = io.ErrUnexpectedEOF
			return
		}
		if _, err = r.ReadAt(b[8:], offset+8); err != nil {
			return
		}
		n := binary.BigEndian.Uint64(b[8:])
		if n > uint64(end-offset) {
			err = io.ErrUnexpectedEOF
			return
		}
		length = int64(n)
		header = 16
	}
	// Size zero means "until EOF"; a crashed write cannot prove completeness.
	if length < header || length > end-offset {
		err = io.ErrUnexpectedEOF
	}
	return
}
