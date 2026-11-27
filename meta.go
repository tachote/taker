package main

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"strings"
)

// sha256Hex is the fingerprint an evidence set is checked against: the report
// carries it and the PNG embeds it, so a reviewer can tie the image to the
// exact bytes that were rendered.
func sha256Hex(b []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// pngWithMeta encodes img as PNG and inserts text metadata chunks before IEND.
// Provenance travels inside the image: a PNG detached from the run — the usual
// case once it is pasted into a report — still states which command, revision
// and input hashes produced it.
func pngWithMeta(img image.Image, meta [][2]string) ([]byte, error) {
	var buf bytes.Buffer
	// BestSpeed skips the per-row adaptive filter search and the slow deflate
	// levels. Evidence is mostly flat panel colour, so the file grows ~4% while
	// encoding — the largest cost of a run once rendering is fast — drops ~30%.
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	raw := buf.Bytes()
	if len(meta) == 0 {
		return raw, nil
	}
	// IEND is the mandatory last chunk: 4-byte length (0) + "IEND" + CRC.
	iend := len(raw) - 12
	if iend < 8 || string(raw[iend+4:iend+8]) != "IEND" {
		return raw, nil
	}
	var out bytes.Buffer
	out.Grow(len(raw) + len(meta)*80)
	out.Write(raw[:iend])
	for _, kv := range meta {
		out.Write(textChunk(kv[0], kv[1]))
	}
	out.Write(raw[iend:])
	return out.Bytes(), nil
}

// textChunk builds the chunk for one value. tEXt is ISO-8859-1 by definition,
// so UTF-8 written there reads back garbled — a Spanish caption came out as
// InyecciÃ³n in exiftool. A value with any non-ASCII byte goes out as iTXt,
// whose text is UTF-8; pure ASCII stays tEXt, which every reader understands.
func textChunk(key, val string) []byte {
	ctype := "tEXt"
	payload := make([]byte, 0, len(key)+5+len(val))
	payload = append(payload, key...)
	payload = append(payload, 0)
	if !isASCII(val) {
		ctype = "iTXt"
		// Uncompressed (flag 0, method 0), no language tag, no translated
		// keyword: each empty field is its zero terminator.
		payload = append(payload, 0, 0, 0, 0)
	}
	payload = append(payload, val...)

	var out bytes.Buffer
	out.Grow(12 + len(payload))
	_ = binary.Write(&out, binary.BigEndian, uint32(len(payload)))
	out.WriteString(ctype)
	out.Write(payload)

	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte(ctype))
	_, _ = crc.Write(payload)
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], crc.Sum32())
	out.Write(sum[:])
	return out.Bytes()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// pngText reads the text chunks of a PNG — tEXt, zTXt and iTXt, compressed
// or not — into a map, so a taker image's provenance can be read back. A
// later chunk with the same keyword wins, as it would in most readers.
func pngText(data []byte) (map[string]string, error) {
	if !bytes.HasPrefix(data, pngSignature) {
		return nil, fmt.Errorf("not a PNG")
	}
	out := map[string]string{}
	for p := len(pngSignature); p+12 <= len(data); {
		n := int(binary.BigEndian.Uint32(data[p:]))
		typ := string(data[p+4 : p+8])
		if n < 0 || p+12+n > len(data) {
			return nil, fmt.Errorf("truncated %s chunk", typ)
		}
		body := data[p+8 : p+8+n]
		p += 12 + n
		key, rest, ok := bytes.Cut(body, []byte{0})
		if !ok && typ != "IEND" {
			continue
		}
		switch typ {
		case "tEXt":
			out[string(key)] = latin1(rest)
		case "zTXt":
			if len(rest) < 1 {
				continue
			}
			if v, err := inflate(rest[1:]); err == nil {
				out[string(key)] = latin1(v)
			}
		case "iTXt":
			// flag, method, language\0, translated keyword\0, text
			if len(rest) < 2 {
				continue
			}
			compressed := rest[0] == 1
			rest = rest[2:]
			_, rest, ok1 := bytes.Cut(rest, []byte{0})
			_, text, ok2 := bytes.Cut(rest, []byte{0})
			if !ok1 || !ok2 {
				continue
			}
			if compressed {
				v, err := inflate(text)
				if err != nil {
					continue
				}
				text = v
			}
			out[string(key)] = string(text)
		case "IEND":
			return out, nil
		}
	}
	return out, nil
}

func latin1(b []byte) string {
	if isASCII(string(b)) {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// inflate decompresses a zlib stream, capped: a text chunk is a few hundred
// bytes, and a crafted one must not expand into gigabytes.
func inflate(b []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(io.LimitReader(zr, 1<<20))
}

// gifWithComment inserts a Comment Extension holding meta just before the
// GIF trailer, one "key=value" per line. It is the GIF's only place for text
// that every decoder skips safely. A newline inside a value is written as
// "\n" so each line stays one entry. The text is UTF-8: the format asks for
// 7-bit ASCII, and an ASCII-only value — every key, hash and timestamp — is
// exactly that.
func gifWithComment(data []byte, meta [][2]string) []byte {
	if len(meta) == 0 || len(data) == 0 || data[len(data)-1] != 0x3b {
		return data
	}
	var text strings.Builder
	for i, kv := range meta {
		if i > 0 {
			text.WriteByte('\n')
		}
		text.WriteString(kv[0] + "=" + strings.ReplaceAll(kv[1], "\n", `\n`))
	}
	t := text.String()
	var out bytes.Buffer
	out.Grow(len(data) + len(t) + len(t)/255 + 4)
	out.Write(data[:len(data)-1])
	out.Write([]byte{0x21, 0xfe})
	for len(t) > 0 {
		k := min(255, len(t))
		out.WriteByte(byte(k))
		out.WriteString(t[:k])
		t = t[k:]
	}
	out.WriteByte(0)
	out.WriteByte(0x3b)
	return out.Bytes()
}
