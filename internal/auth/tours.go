package auth

import "context"

// TourSeen reports whether the user finished or skipped a first-run tour.
func (s *Store) TourSeen(ctx context.Context, userID int64, tour string) (bool, error) {
	var seen bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tours_seen WHERE user_id = ? AND tour = ?)`, userID, tour).Scan(&seen)
	return seen, err
}

// FinishTour remembers that the user finished or skipped a tour.
func (s *Store) FinishTour(ctx context.Context, userID int64, tour string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO tours_seen (user_id, tour) VALUES (?, ?)`, userID, tour)
	return err
}

// ResetTours makes every tour show again for the user.
func (s *Store) ResetTours(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tours_seen WHERE user_id = ?`, userID)
	return err
}
