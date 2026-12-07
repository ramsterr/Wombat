package tools

import "github.com/ramsterr/Wombat/internal/media"

// Image limits live in internal/media so every ingestion point shares them.
const (
	maxImageDimension = media.DefaultMaxDimension
	maxImageBytes     = media.MaxSourceBytes
)

// imageOptions gives the shared image preparation its output directory. The
// spill directory is already the place for large tool output and is cleaned
// up with the session.
func imageOptions(env *Env) media.Options {
	dir := ""
	if env != nil {
		dir = env.SpillDir()
	}
	return media.Options{Dir: dir}
}
