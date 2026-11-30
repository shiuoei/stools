package recorder

import (
	"bytes"
	"image"
	"testing"
	"time"
)

func blackNV12(w, h int) []byte {
	p := make([]byte, w*h*3/2)
	for i := range w * h {
		p[i] = 16
	}
	for i := w * h; i < len(p); i++ {
		p[i] = 128
	}
	return p
}

func TestShortcutEffectsExcludeTypingAndExpire(t *testing.T) {
	for _, key := range []uint32{'A', '1', 13, 32} {
		if ShortcutLabel(0, key) != "" || ShortcutLabel(ModShift, key) != "" {
			t.Fatal("plain typing included in shortcut captions")
		}
	}
	if ShortcutLabel(ModControl|ModShift, 'C') != "Ctrl+Shift+C" || ShortcutLabel(0, 0x70) != "F1" || ShortcutLabel(ModControl, 0xffff) != "" {
		t.Fatal("incorrect shortcut label")
	}
	base := blackNV12(320, 180)
	p := bytes.Clone(base)
	var e Effects
	e.Key(0, 'A', 0)
	e.Draw(p, 320, 180, 0)
	if !bytes.Equal(base, p) {
		t.Fatal("typing appeared in video")
	}
	e.Key(ModControl, 'C', 0)
	e.Draw(p, 320, 180, time.Second)
	if bytes.Equal(base, p) {
		t.Fatal("shortcut caption missing")
	}
	p = bytes.Clone(base)
	e.Draw(p, 320, 180, 3*time.Second)
	if !bytes.Equal(base, p) || e.tile != nil || e.label != "" {
		t.Fatal("expired input retained")
	}
}

func TestClickEffectsAreBoundedAndNeverTouchOutsideFrame(t *testing.T) {
	var e Effects
	for i := range 100 {
		e.Click(image.Pt(i%64, i%48), i%2 != 0, 0)
	}
	if e.count != 8 {
		t.Fatal("click timeline grew without bound")
	}
	base := blackNV12(64, 48)
	guarded := append(bytes.Clone(base), bytes.Repeat([]byte{0xCD}, 16)...)
	e.Draw(guarded[:len(base)], 64, 48, 100*time.Millisecond)
	if bytes.Equal(base, guarded[:len(base)]) {
		t.Fatal("click effects missing")
	}
	if !bytes.Equal(guarded[len(base):], bytes.Repeat([]byte{0xCD}, 16)) {
		t.Fatal("overlay exceeded frame")
	}
	fresh := bytes.Clone(base)
	e.Draw(fresh, 64, 48, time.Second)
	if !bytes.Equal(base, fresh) || e.count != 0 {
		t.Fatal("click effects persisted into fresh frame")
	}
	for _, point := range []image.Point{image.Pt(0, 0), image.Pt(63, 47), image.Pt(-10, -10)} {
		e.Click(point, false, time.Second)
		e.Draw(fresh, 64, 48, time.Second)
	}
}
