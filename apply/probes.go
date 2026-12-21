package apply

import (
	"os"
	"sync"
	"time"

	"github.com/deranjer/media-tidy/media"
)

// Probes remembers what files hold, so looking at a page again doesn't read
// them again. A file with another size or date is read afresh. The zero value
// is ready to use; what Probe returns is shared and must not be changed.
type Probes struct {
	mu   sync.Mutex
	seen map[string]probed
}

type probed struct {
	size int64
	mod  time.Time
	file *media.File
}

const maxProbes = 2000

// Probe reads the tracks of the file at path, or remembers them.
func (c *Probes) Probe(path string) (*media.File, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	p, ok := c.seen[path]
	c.mu.Unlock()
	if ok && p.size == st.Size() && p.mod.Equal(st.ModTime()) {
		return p.file, nil
	}
	b, err := BackendFor(path)
	if err != nil {
		return nil, err
	}
	f, err := b.Probe(path)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]probed{}
	}
	for old := range c.seen { // any one makes room
		if len(c.seen) < maxProbes {
			break
		}
		delete(c.seen, old)
	}
	c.seen[path] = probed{st.Size(), st.ModTime(), f}
	return f, nil
}
