package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

// ErrLockUnsupported is returned when the filesystem holding the state file
// cannot lock files.
var ErrLockUnsupported = errors.New("file locking is not supported here")

const lockPoll = 250 * time.Millisecond

// Lock takes the lock shared by every process using this state file, waiting
// until it is free or ctx is done. waiting is called once if it has to wait.
// The operating system drops the lock when the process exits, however it
// exits, so it can never be left behind.
func (s *Store) Lock(ctx context.Context, waiting func()) (release func(), err error) {
	f, err := os.OpenFile(s.path+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	for first := true; ; first = false {
		if err := ctx.Err(); err != nil {
			f.Close()
			return nil, err
		}
		ok, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", f.Name(), err)
		}
		if ok {
			// Closing releases the lock. The file itself stays: removing it
			// would let two processes lock different files.
			return func() { f.Close() }, nil
		}
		if first && waiting != nil {
			waiting()
		}
		select {
		case <-ctx.Done():
		case <-time.After(lockPoll):
		}
	}
}
