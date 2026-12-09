package gnoweb

import (
	"context"
	"fmt"
	"log/slog"
)

// maxLoggedValueBytes bounds the text one log attribute keeps, in bytes, the
// 512 the panic payloads are already cut to.
const maxLoggedValueBytes = 512

// clipHandler cuts the text of every attribute a line carries, a string, an
// error or any other value but a number, a bool, a time or a duration, when it
// is longer than 512 bytes: it keeps the first 512 and replaces each byte
// outside printable ASCII, each quote and each backslash with '?', so a log
// handler escapes none of the kept bytes and a cut mid-character leaves no
// invalid UTF-8. A shorter value stays whole, which the log handler escapes to
// at most a few KiB. A visitor's URL, path or query reaches many lines, often
// inside an error, and none of them grows with it.
type clipHandler struct{ slog.Handler }

func (h clipHandler) Handle(ctx context.Context, r slog.Record) error {
	clipped := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clipped.AddAttrs(clipAttr(a))
		return true
	})
	return h.Handler.Handle(ctx, clipped)
}

func (h clipHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return clipHandler{h.Handler.WithAttrs(clipAttrs(attrs))}
}

func (h clipHandler) WithGroup(name string) slog.Handler {
	return clipHandler{h.Handler.WithGroup(name)}
}

func clipAttr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, clipLogText(v.String()))
	case slog.KindAny:
		if v.Any() != nil {
			return slog.String(a.Key, clipLogText(fmt.Sprint(v.Any())))
		}
	case slog.KindGroup:
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(clipAttrs(v.Group())...)}
	}
	return slog.Attr{Key: a.Key, Value: v}
}

func clipAttrs(attrs []slog.Attr) []slog.Attr {
	clipped := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clipped[i] = clipAttr(a)
	}
	return clipped
}

func clipLogText(s string) string {
	if len(s) <= maxLoggedValueBytes {
		return s
	}

	clipped := []byte(s[:maxLoggedValueBytes])
	for i, c := range clipped {
		if c < ' ' || c > '~' || c == '"' || c == '\\' {
			clipped[i] = '?'
		}
	}
	return string(clipped)
}
