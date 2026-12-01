package serviceLogImpl

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	serviceLog "github.com/wensboy/lightpc/backend/domain/service/log"
	interLog "github.com/wensboy/lightpc/backend/internal/log"
)

// configKey is the subtree the service reads. Everything it needs is there: the document is the default, so there is no
// second set of values in code.
const configKey = "default.runtime.services.log"

// defaultGroup is the group a record without one is filed under. It is a reading convention rather than a configuration
// value: a record that names no group still has to appear in the group whose name says "everything".
const defaultGroup = "global"

// Filter names the document uses to select an implementation.
const (
	filterGroup   = "group.filter.log.services"
	filterLevel   = "level.filter.log.services"
	filterPattern = "rigexp.filter.log.services"
)

// levelFilter lets through the levels the interface has ticked.
//
// The interface sends a set rather than a floor, because the menu ticks levels one by one. An empty set disables the
// filter instead of rejecting everything: a cleared menu means "show all", which is what the toolbar shows before the
// user touches it.
type levelFilter = interLog.BoundFilter[serviceLog.LogRecordDto, []int64]

// patternFilter lets through the records whose message or detail matches an expression.
//
// An empty expression disables the filter, and so does one that does not compile: a half typed expression must not blank
// the list while it is being written.
type patternFilter = interLog.BoundFilter[serviceLog.LogRecordDto, string]

// groupFilter keeps the records filed under one group.
//
// A group is a value inside detail rather than a column, so the filter decodes detail to read it. A record that carries
// no group is filed under defaultGroup: it was written by someone who did not care which group it belonged to, and
// leaving it out would make it invisible in every view.
type groupFilter = interLog.BoundFilter[serviceLog.LogRecordDto, string]

// NewLevelFilter builds the level step.
func NewLevelFilter(levels []int64) *levelFilter {
	return interLog.NewBoundFilter(levels, func(allowed []int64, records []serviceLog.LogRecordDto) ([]serviceLog.LogRecordDto, error) {
		if len(allowed) == 0 {
			return records, nil
		}
		set := make(map[int64]struct{}, len(allowed))
		for _, level := range allowed {
			set[level] = struct{}{}
		}

		kept := records[:0]
		for _, record := range records {
			if _, ok := set[record.Level]; ok {
				kept = append(kept, record)
			}
		}
		return kept, nil
	})
}

// NewPatternFilter builds the expression step.
//
// Only the two text fields are searched. The level, the instant and the group are metadata: matching them would make a
// search for "4" return every warning, which is not what someone typing a keyword expects.
func NewPatternFilter(text string) *patternFilter {
	return interLog.NewBoundFilter(text, func(pattern string, records []serviceLog.LogRecordDto) ([]serviceLog.LogRecordDto, error) {
		if strings.TrimSpace(pattern) == "" {
			return records, nil
		}
		compiled, err := regexp.Compile(pattern)
		if err != nil {
			return records, nil
		}

		kept := records[:0]
		for _, record := range records {
			if compiled.MatchString(record.Msg) || (record.Detail != "" && compiled.MatchString(record.Detail)) {
				kept = append(kept, record)
			}
		}
		return kept, nil
	})
}

// NewGroupFilter builds the group step.
func NewGroupFilter(group string) *groupFilter {
	return interLog.NewBoundFilter(group, func(wanted string, records []serviceLog.LogRecordDto) ([]serviceLog.LogRecordDto, error) {
		if strings.TrimSpace(wanted) == "" {
			return records, nil
		}

		kept := records[:0]
		for _, record := range records {
			if groupOf(record.Detail) == wanted {
				kept = append(kept, record)
			}
		}
		return kept, nil
	})
}

// buildFilters turns the declared steps into the chain the service runs.
//
// The order is the document's, and a name the service does not know is a mistake rather than something to skip: a filter
// silently missing from the pipeline is harder to notice than a start up that names it.
func buildFilters(steps []serviceLog.FilterConfig) (
	*interLog.FilterChain[serviceLog.LogRecordDto],
	*levelFilter,
	*patternFilter,
	*groupFilter,
	error,
) {
	levels := NewLevelFilter(nil)
	pattern := NewPatternFilter("")
	group := NewGroupFilter(defaultGroup)

	chain := make([]interLog.Filter[serviceLog.LogRecordDto], 0, len(steps))
	for _, step := range steps {
		if !step.Enable {
			continue
		}
		switch step.Name {
		case filterLevel:
			levels.Set(levelsOf(step.BindParams))
			chain = append(chain, levels)
		case filterPattern:
			pattern.Set(textOf(step.BindParams, "text"))
			chain = append(chain, pattern)
		case filterGroup:
			group.Set(textOf(step.BindParams, "group"))
			chain = append(chain, group)
		default:
			return nil, nil, nil, nil, fmt.Errorf("log filter %q is not implemented", step.Name)
		}
	}
	return interLog.NewFilterChain(chain...), levels, pattern, group, nil
}

// levelsOf reads the levels a step allows, as slog.Level values.
func levelsOf(params map[string]any) []int64 {
	raw, _ := params["levels"].([]any)
	levels := make([]int64, 0, len(raw))
	for _, entry := range raw {
		name, _ := entry.(string)
		levels = append(levels, int64(interLog.ParseLevel(name)))
	}
	return levels
}

// textOf reads one string parameter, or the empty string when the step does not set it.
func textOf(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return value
}

// groupOf reads the group a record names, or the default when it names none.
func groupOf(detail string) string {
	if detail == "" {
		return defaultGroup
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(detail), &decoded); err != nil {
		return defaultGroup
	}
	group, _ := decoded["group"].(string)
	if group == "" {
		return defaultGroup
	}
	return group
}
