package log

import (
	"bufio"
	"context"
	"fmt"
	"os"

	"github.com/jmoiron/sqlx"
)

// Listener reads records back from wherever a handler wrote them.
//
// The direction is the opposite of a handler: a handler owns a sink and pushes records into it, a listener owns a source
// and pulls records out of it. Nothing here filters, enriches or orders - a listener answers exactly what its source
// holds between two positions, and a caller that wants more composes that on top.
type Listener[T any] interface {
	Retrieve(ctx context.Context, since, count int) ([]T, error)
}

// FileListenerOption configures a FileListener.
type FileListenerOption[T any] struct {
	// Path is the file to read.
	Path string
	// Decode turns one line into a record.
	//
	// The listener does not know the format by itself: the handler that wrote the file chose it, so whoever reads the
	// file knows which handler produced it and supplies the matching decoder.
	Decode func(line []byte) (T, error)
}

// FileListener reads records back from a file.
type FileListener[T any] struct {
	path   string
	decode func(line []byte) (T, error)
}

// NewFileListener builds a listener over opt.Path.
func NewFileListener[T any](opt FileListenerOption[T]) *FileListener[T] {
	return &FileListener[T]{path: opt.Path, decode: opt.Decode}
}

// Retrieve implements Listener: the records after skipping since, up to count of them.
//
// A line that cannot be decoded is skipped rather than failing the read: the last line of a file being written is
// routinely cut in half, and one such line must not make the rest of the history unreadable. Everything that is not a
// malformed line is reported, because a read error is a property of the source rather than of a record.
func (l *FileListener[T]) Retrieve(ctx context.Context, since, count int) ([]T, error) {
	if count <= 0 {
		return []T{}, nil
	}
	if l.decode == nil {
		return nil, fmt.Errorf("log listener: %s has no decoder", l.path)
	}

	file, err := os.Open(l.path)
	if err != nil {
		return nil, fmt.Errorf("log listener: open %s: %w", l.path, err)
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	// A record can carry a stack trace, so the default line limit is too small to read back what the handler wrote.
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	records := make([]T, 0, count)
	skipped := 0
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if skipped < since {
			skipped++
			continue
		}

		record, err := l.decode(scanner.Bytes())
		if err != nil {
			continue
		}
		records = append(records, record)
		if len(records) >= count {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("log listener: read %s: %w", l.path, err)
	}
	return records, nil
}

// DbListenerOption configures a DbListener.
type DbListenerOption[T any] struct {
	// Db is the pool to read through. The listener never opens or closes it.
	Db *sqlx.DB
	// Query selects the rows to read, named after the two parameters it is given: :since and :count.
	//
	// It carries its own ORDER BY and WHERE, because the listener has no opinion about which records belong together;
	// only the window is fixed by the contract.
	Query string
	// Scan turns the current row into a record.
	Scan func(rows *sqlx.Rows) (T, error)
}

// DbListener reads records back through a query.
type DbListener[T any] struct {
	db    *sqlx.DB
	query string
	scan  func(rows *sqlx.Rows) (T, error)
}

// NewDbListener builds a listener over opt.Db and opt.Query.
func NewDbListener[T any](opt DbListenerOption[T]) *DbListener[T] {
	return &DbListener[T]{db: opt.Db, query: opt.Query, scan: opt.Scan}
}

// Retrieve implements Listener: the rows the query selects for the window.
//
// The window travels as parameters rather than as text: the statement is the caller's, and appending positions to it
// would mean the caller has to know how the listener paginates.
func (l *DbListener[T]) Retrieve(ctx context.Context, since, count int) ([]T, error) {
	if count <= 0 {
		return []T{}, nil
	}
	if l.db == nil || l.query == "" {
		return nil, fmt.Errorf("log listener: the database query is not configured")
	}
	if l.scan == nil {
		return nil, fmt.Errorf("log listener: the database query has no scanner")
	}

	rows, err := l.db.NamedQueryContext(ctx, l.query, map[string]any{"since": since, "count": count})
	if err != nil {
		return nil, fmt.Errorf("log listener: query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	records := make([]T, 0, count)
	for rows.Next() {
		record, err := l.scan(rows)
		if err != nil {
			return nil, fmt.Errorf("log listener: scan: %w", err)
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("log listener: iterate: %w", err)
	}
	return records, nil
}
