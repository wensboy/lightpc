package log

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// SerializerText is the default serializer name.
	SerializerText = "text"
	// SerializerJSON selects the JSON serializer.
	SerializerJSON = "json"
)

// ParseLevel maps the configured level text to slog.Level. Unknown or empty text falls back to
// LevelInfo so a typo never silences a sink.
func ParseLevel(text string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// ParseMode maps the configured octal text such as "0o644" to os.FileMode. Invalid or empty text
// falls back to 0o644.
func ParseMode(text string) os.FileMode {
	if text == "" {
		return 0o644
	}
	mode, err := strconv.ParseUint(strings.TrimSpace(text), 0, 32)
	if err != nil {
		return 0o644
	}
	return os.FileMode(mode)
}

// SerializeAttributes renders attributes with the serializer named by kind.
//
// It exists because the database handler stores attributes in a column rather than writing them to a stream: the shape
// still has to be the one NewSerializer decides, so the two never drift into separate notions of what "json" means.
func SerializeAttributes(kind string, option SerializerOption, attributes map[string]any) (string, error) {
	if len(attributes) == 0 {
		return "", nil
	}

	// The built in fields are dropped: this call renders attributes only, and the table has a column for each of them.
	option.ReplaceAttr = func(groups []string, attr slog.Attr) slog.Attr {
		switch attr.Key {
		case slog.TimeKey, slog.LevelKey, slog.MessageKey:
			return slog.Attr{}
		}
		return attr
	}

	var buffer strings.Builder
	serializer := NewSerializer(kind, option, &buffer)

	record := slog.NewRecord(time.Time{}, slog.LevelInfo, "", 0)
	for key, value := range attributes {
		record.AddAttrs(slog.Any(key, value))
	}
	if err := serializer.Handle(context.Background(), record); err != nil {
		return "", err
	}
	return strings.TrimSpace(buffer.String()), nil
}

// NewSerializer builds the serializer named by kind. Anything other than SerializerJSON yields the
// text serializer, so an unknown value degrades to the default instead of failing.
func NewSerializer(kind string, option SerializerOption, out io.Writer) slog.Handler {
	if strings.EqualFold(strings.TrimSpace(kind), SerializerJSON) {
		return slog.NewJSONHandler(out, &option)
	}
	return slog.NewTextHandler(out, &option)
}
