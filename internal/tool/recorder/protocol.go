package recorder

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
)

const MaxMessageBytes = 64 << 10

// ReadMessage bounds allocations before decoding. A pipe belongs to one session.
func ReadMessage(r io.Reader) (Message, error) {
	var m Message
	var size uint32
	if err := binary.Read(r, binary.LittleEndian, &size); err != nil {
		return m, err
	}
	if size == 0 || size > MaxMessageBytes {
		return m, errors.New("录制协议消息大小无效")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return m, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return m, errors.New("录制协议消息无效")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return Message{}, errors.New("录制协议包含多余数据")
	}
	if m.Version != ProtocolVersion {
		return Message{}, errors.New("录制引擎协议版本不匹配")
	}
	return m, nil
}

func WriteMessage(w io.Writer, m Message) error {
	m.Version = ProtocolVersion
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > MaxMessageBytes {
		return errors.New("录制协议消息超过限制")
	}
	var header [4]byte
	binary.LittleEndian.PutUint32(header[:], uint32(len(b)))
	return writeAll(w, append(header[:], b...))
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(b) {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
