package lifecycle

import (
	"context"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// LeaseInterval is the pause between two signs of life.
	LeaseInterval = 3 * time.Second

	// LeaseDuration is how long a replica counts as alive without one.
	LeaseDuration = 10 * time.Second
)

// Lease keeps a replica alive in the eyes of the others.
type Lease struct {
	renew   func(ctx context.Context) humane.Error
	clock   func() time.Time
	renewed atomic.Int64
}

// LeaseOption configures a Lease.
type LeaseOption func(*Lease)

// WithLeaseClock injects the clock.
func WithLeaseClock(clock func() time.Time) LeaseOption {
	return func(lease *Lease) { lease.clock = clock }
}

// NewLease returns a lease that is kept by calling renew.
func NewLease(renew func(ctx context.Context) humane.Error, options ...LeaseOption) *Lease {
	lease := &Lease{renew: renew, clock: time.Now}
	for _, option := range options {
		option(lease)
	}

	return lease
}

// Renew gives one sign of life.
func (lease *Lease) Renew(ctx context.Context) humane.Error {
	// The time before the call is the safe side: the lease in Redis starts
	// later than that.
	before := lease.clock()

	if renewErr := lease.renew(ctx); renewErr != nil {
		return renewErr
	}

	lease.renewed.Store(before.UnixNano())

	return nil
}

// Held reports whether the others still see this replica as alive.
func (lease *Lease) Held() bool {
	return lease.clock().Sub(time.Unix(0, lease.renewed.Load())) < LeaseDuration
}
