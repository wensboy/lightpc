package log

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"
	_ "github.com/mattn/go-sqlite3"
)

// row is a record as the two listeners hand it back, kept deliberately plain: neither listener needs the record to know
// anything about where it came from.
type row struct {
	Message string `json:"msg" db:"msg"`
}

func TestFileListenerReadsTheWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.log")
	lines := []string{
		`{"msg":"one"}`,
		`{"msg":"two"}`,
		`{"msg":"three"}`,
	}
	content := ""
	for _, line := range lines {
		content += line + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	listener := NewFileListener(FileListenerOption[row]{
		Path: path,
		Decode: func(line []byte) (row, error) {
			var decoded row
			if err := json.Unmarshal(line, &decoded); err != nil {
				return row{}, err
			}
			return decoded, nil
		},
	})

	records, err := listener.Retrieve(context.Background(), 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].Message != "two" || records[1].Message != "three" {
		t.Fatalf("records = %+v", records)
	}
}

func TestFileListenerSkipsAMalformedLine(t *testing.T) {
	// The last line of a file being written is routinely cut in half; that must not hide what came before it.
	path := filepath.Join(t.TempDir(), "records.log")
	content := "{\"msg\":\"one\"}\n{\"msg\":\"two\"}\n{\"msg\":\"thr"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	listener := NewFileListener(FileListenerOption[row]{
		Path: path,
		Decode: func(line []byte) (row, error) {
			var decoded row
			if err := json.Unmarshal(line, &decoded); err != nil {
				return row{}, err
			}
			return decoded, nil
		},
	})

	records, err := listener.Retrieve(context.Background(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[1].Message != "two" {
		t.Fatalf("records = %+v", records)
	}
}

func TestDbListenerReadsTheWindow(t *testing.T) {
	db, err := sqlx.Connect("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.Exec(`CREATE TABLE log (id INTEGER PRIMARY KEY, msg TEXT)`); err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"one", "two", "three"} {
		if _, err := db.Exec(`INSERT INTO log (msg) VALUES (?)`, message); err != nil {
			t.Fatal(err)
		}
	}

	listener := NewDbListener(DbListenerOption[row]{
		Db:    db,
		Query: `SELECT msg FROM log ORDER BY id LIMIT :count OFFSET :since`,
		Scan: func(rows *sqlx.Rows) (row, error) {
			var scanned row
			err := rows.StructScan(&scanned)
			return scanned, err
		},
	})

	records, err := listener.Retrieve(context.Background(), 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].Message != "two" || records[1].Message != "three" {
		t.Fatalf("records = %+v", records)
	}
}

func TestListenersAnswerNothingForAnEmptyWindow(t *testing.T) {
	// A count of zero is a window with no room, not an error: the caller may ask before it knows there is more.
	path := filepath.Join(t.TempDir(), "records.log")
	if err := os.WriteFile(path, []byte("{\"msg\":\"one\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	listener := NewFileListener(FileListenerOption[row]{
		Path: path,
		Decode: func(line []byte) (row, error) {
			return row{Message: string(line)}, nil
		},
	})

	records, err := listener.Retrieve(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("records = %+v", records)
	}
}
