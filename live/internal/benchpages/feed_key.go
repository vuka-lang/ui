package benchpages

// BroadcastKey shares a feed's broadcast renders with the other feeds
// (live.InfoBatchShared): every feed shows the same users, changed by the
// same broadcasts.
func (p *FeedPage) BroadcastKey() string { return "feed" }
