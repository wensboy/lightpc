package engineLogImpl

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/jmoiron/sqlx"

	domainEngine "github.com/wensboy/lightpc/backend/domain/engine"
	engineLog "github.com/wensboy/lightpc/backend/domain/engine/log"
	"github.com/wensboy/lightpc/backend/internal/cast"
	"github.com/wensboy/lightpc/backend/internal/config"
	interError "github.com/wensboy/lightpc/backend/internal/error"
	interLog "github.com/wensboy/lightpc/backend/internal/log"
)

// handlersFor opens every output of one entry and returns the bound handlers.
//
// It runs during Init rather than at construction, because the store engine has created the root directory by then.
// Level filtering belongs to the outer handler, so the serializer keeps its own default.
//
// The path decides what an output is, not the handler field: a path carries a scheme, and the scheme says whether the
// records go to a terminal, a file or a table. The handler field stays as the label the document author wrote, and a
// value that disagrees with the path is reported rather than followed.
func handlersFor(entry logEntry, engines map[string]domainEngine.Engine) []slog.Handler {
	// The database engine is resolved once for the whole entry: every database output asks it for a pool, and a lookup
	// per output would repeat the same map walk for a key that cannot change in between.
	database, hasDatabase := engines[domainEngine.EngineDep(domainEngine.GroupStore, domainEngine.NameDb)]

	handlers := make([]slog.Handler, 0, len(entry.outputs))
	for _, output := range entry.outputs {
		serializer := interLog.SerializerOption{AddSource: output.serializer.EnableSource}

		resource, err := config.NewResource(output.path)
		if err != nil {
			slog.Default().Warn("log output skipped", "group", "log", "path", output.path,
				"err", interError.Retrieve(engineLog.ErrKeyHandlerFailed).Wrap(err))
			continue
		}

		switch {
		case resource.IsLocal():
			// A local path is either a terminal or a file, and the name after the scheme is what tells them apart.
			switch strings.ToLower(strings.TrimPrefix(resource.String(), config.SchemeLocal+"://")) {
			case "stdout":
				handlers = append(handlers, consoleHandler(serializer, output, entry, os.Stdout))
			case "stderr":
				handlers = append(handlers, consoleHandler(serializer, output, entry, os.Stderr))
			default:
				filePath, ok := LocalTarget(resource, entry.name)
				if !ok {
					continue
				}
				handlers = append(handlers, interLog.NewFileHandler(interLog.FileOption{
					SerializerOption: serializer,
					Serializer:       output.serializer.Type,
					Path:             filePath,
					Mode:             int(interLog.ParseMode(output.mode)),
				}).WithLevel(entry.level))
			}

		case resource.IsRef():
			// A ref names an instance another engine holds, so the records go wherever that instance is.
			key, err := resource.ResourceRef()
			if err != nil {
				slog.Default().Warn("log output skipped", "group", "log", "path", output.path,
					"err", interError.Retrieve(engineLog.ErrKeyHandlerFailed).Wrap(err))
				continue
			}
			if hasDatabase {
				if resource, ok := database.Resource(key); ok {
					if pool, ok := cast.As[*sqlx.DB](resource); ok {
						handlers = append(handlers, databaseHandler(serializer, output, entry, pool))
						continue
					}
				}
			}
			slog.Default().Warn("log output skipped", "group", "log", "path", output.path,
				"err", interError.Retrieve(engineLog.ErrKeyHandlerFailed).Wrap(fmt.Errorf("resource %q is not a database", key)))

		case resource.HasScheme():
			// A driver scheme carries its own dsn, so the output names a database outright.
			pool, err := sqlx.Open(resource.Scheme(), strings.TrimPrefix(resource.String(), resource.Scheme()+"://"))
			if err != nil {
				slog.Default().Warn("log output skipped", "group", "log", "path", output.path,
					"err", interError.Retrieve(engineLog.ErrKeyHandlerFailed).Wrap(err))
				continue
			}
			handlers = append(handlers, databaseHandler(serializer, output, entry, pool))

		default:
			slog.Default().Warn("log output skipped", "group", "log", "path", output.path,
				"err", interError.Retrieve(engineLog.ErrKeyInvalidItem))
		}
	}
	return handlers
}

// consoleHandler builds the handler that writes to one of the standard streams.
func consoleHandler(serializer interLog.SerializerOption, output logOutput, entry logEntry, out io.Writer) slog.Handler {
	return interLog.NewConsoleHandler(interLog.ConsoleOption{
		SerializerOption: serializer,
		Serializer:       output.serializer.Type,
		Out:              out,
	}).WithLevel(entry.level)
}

// databaseHandler builds the handler that inserts through pool.
func databaseHandler(serializer interLog.SerializerOption, output logOutput, entry logEntry, pool *sqlx.DB) slog.Handler {
	return interLog.NewDatabaseHandler(interLog.DatabaseOption{
		SerializerOption: serializer,
		Serializer:       output.serializer.Type,
		Db:               pool,
		Statement:        logInsertStatement,
	}).WithLevel(entry.level)
}

// FileTargets returns the absolute path of every file output in items.
//
// It answers what only this file knows - which outputs name a file rather than a terminal or a database - and leaves the
// directory to the caller: creating it is a start up decision, not something a handler does while it is being built.
func FileTargets(items []engineLog.LogEntry) []string {
	targets := make([]string, 0, len(items))
	for _, entry := range entriesOf(items) {
		for _, output := range entry.outputs {
			resource, err := config.NewResource(output.path)
			if err != nil || !resource.IsLocal() || IsConsoleTarget(resource) {
				continue
			}
			filePath, ok := LocalTarget(resource, entry.name)
			if !ok {
				continue
			}
			targets = append(targets, filePath)
		}
	}
	return targets
}

// LocalTarget resolves the configured path of a file output to the absolute path the handler writes to.
//
// A path that names an embedded resource is refused: embedded content is read only, and a log file has to be
// written. The reason is logged here so a misconfigured entry is visible without the engine failing.
func LocalTarget(resource config.Resource, name string) (string, bool) {
	if resource.IsEmbed() {
		slog.Default().Warn("log output skipped", "group", "log", "name", name,
			"err", interError.Retrieve(engineLog.ErrKeyHandlerFailed).Wrap(fmt.Errorf("embedded content is read only")))
		return "", false
	}

	filePath, err := resource.FsPath()
	if err != nil {
		slog.Default().Warn("log output skipped", "group", "log", "path", resource.String(),
			"err", interError.Retrieve(engineLog.ErrKeyHandlerFailed).Wrap(err))
		return "", false
	}
	return filePath, true
}

// IsConsoleTarget reports whether a local path names one of the standard streams rather than a file.
func IsConsoleTarget(resource config.Resource) bool {
	name := strings.ToLower(strings.TrimPrefix(resource.String(), config.SchemeLocal+"://"))
	return name == "stdout" || name == "stderr"
}
