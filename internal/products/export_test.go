package products

import "context"

// SyncSource syncs one source in the foreground.
func (s *Service) SyncSource(ctx context.Context, src Source) (SyncStats, error) {
	return s.sync(ctx, src)
}

// WaitForSyncs waits for background syncs to end.
func (s *Service) WaitForSyncs() { s.jobs.Wait() }
