package pipeline

import "time"

// NewMusicBrainzClientForTest returns a client whose requests reach baseURL,
// with test timings, for tests outside this package.
func NewMusicBrainzClientForTest(baseURL string, rateLimit, backoffBase, backoffMax time.Duration, declineRetries, giveUpLimit int) *MusicBrainzClient {
	c := NewMusicBrainzClient()
	c.baseURL = baseURL
	c.rateLimit = rateLimit
	c.backoffBase = backoffBase
	c.backoffMax = backoffMax
	c.retryAfterMax = backoffMax
	c.declineRetries = declineRetries
	c.giveUpLimit = giveUpLimit
	return c
}
