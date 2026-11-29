package context

import "embed"

// EmbedContext carries the embedded file systems under keys that are paths relative to src.
type EmbedContext map[string]*embed.FS

// FsContext passes paths that a handler can resolve against a local or an embedded file system alike.
type FsContext struct {
	Paths []string
	Fs    *embed.FS
}
