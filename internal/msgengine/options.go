package msgengine

import "time"

// Options are injected dependencies so filesystem behavior stays testable.
type Options struct {
	Paths  Paths
	Source InstallSource
	Now    time.Time
}
