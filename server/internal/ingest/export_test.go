package ingest

// Pending is how many snapshots wait to be applied.
func (in *Ingest) Pending() int {
	in.init()
	return len(in.queue)
}
