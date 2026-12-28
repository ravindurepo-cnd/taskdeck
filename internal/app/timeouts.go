package app

import "time"

// defaultStateSourceTimeout bounds each call to claude or orca made while refreshing.
const defaultStateSourceTimeout = 4 * time.Second

// stateSourceTimeout is how long a refresh waits for claude or orca; tests shorten it.
var stateSourceTimeout = defaultStateSourceTimeout
