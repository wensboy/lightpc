package serviceLogImpl

import (
	"context"
	"slices"

	"github.com/jmoiron/sqlx"

	serviceLog "github.com/wensboy/lightpc/backend/domain/service/log"
)

// latest returns the newest records of one listener from since onwards.
//
// The query is written newest first because that is the direction a cap applies to: the reader wants the most recent
// rows, and asking the index for them lets sqlite stop after limit rows instead of collecting the whole range. The
// caller reverses the slice, so the order that reaches the interface is still oldest first.
//
// Nothing here narrows by listener: the table records what every source wrote, and which source a row came from is a
// value inside detail. A listener that reads its own database has nothing to filter by, and a listener that reads a
// shared one leaves the narrowing to its own filters.
func (s *LogService) latest(ctx context.Context, pool *sqlx.DB, since int64, limit int) ([]serviceLog.LogRecordDto, error) {
	rows, err := pool.QueryxContext(ctx, `SELECT id, level, msg, detail, created_at FROM log
			WHERE created_at > ?
			ORDER BY created_at DESC, id DESC
			LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	records := make([]serviceLog.LogRecordDto, 0, limit)
	for rows.Next() {
		var record serviceLog.LogRecordDto
		if err := rows.Scan(&record.ID, &record.Level, &record.Msg, &record.Detail, &record.CreatedAt); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// The rows arrive newest first; the interface renders top to bottom, so the slice is flipped once at the end
	// rather than sorted.
	for left, right := 0, len(records)-1; left < right; left, right = left+1, right-1 {
		records[left], records[right] = records[right], records[left]
	}
	return records, nil
}

// groupsIn returns every group the given records name, ordered by name.
//
// A group lives inside detail, so this is the one place that decodes it: the table has no column to select on, and a
// value that does not decode is simply a record without a group rather than a failed read.
func groupsIn(records []serviceLog.LogRecordDto) []string {
	seen := map[string]struct{}{}
	for _, record := range records {
		group := groupOf(record.Detail)
		if group == defaultGroup {
			continue
		}
		seen[group] = struct{}{}
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// boundaryOf returns the instant a source is read from, creating it on first sight.
//
// A source discovered after start up begins at the moment it is first asked about, which is the same rule the service
// applies at Init: nothing before the service knew about it is shown.
func (s *LogService) boundaryOf(listener string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	boundary, found := s.boundaries[listener]
	if !found {
		boundary = s.now()
		s.boundaries[listener] = boundary
	}
	return boundary
}
