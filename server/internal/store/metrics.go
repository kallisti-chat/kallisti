package store

// MessagesEver is how many messages were ever stored: deleted ones keep
// their number, so it never goes down.
func (s *Store) MessagesEver() (n int64, err error) {
	err = s.rdb.QueryRow(`SELECT value FROM store_meta WHERE key = 'last_message_id'`).Scan(&n)
	return n, err
}

// UploadBytes is the size of all uploads. It reads the whole table: not
// for every request.
func (s *Store) UploadBytes() (n int64, err error) {
	err = s.rdb.QueryRow(`SELECT coalesce(sum(size), 0) FROM uploads`).Scan(&n)
	return n, err
}
