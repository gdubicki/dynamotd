package dynamotd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDateFormats(t *testing.T) {
	t.Cleanup(func() { require.NoError(t, SetDateFormat(DefaultDateFormat)) })
	evening := time.Date(2026, 5, 6, 22, 30, 5, 0, time.UTC)

	format := func() []string {
		return []string{FormatDate(evening), FormatMinutes(evening), FormatSeconds(evening)}
	}
	iso := []string{"2026-05-06", "2026-05-06 22:30", "2026-05-06 22:30:05 UTC"}
	assert.Equal(t, iso, format())

	require.NoError(t, SetDateFormat("en_US"))
	assert.Equal(t, []string{"May 6, 2026", "May 6, 2026, 10:30 PM", "May 6, 2026, 10:30:05 PM UTC"}, format())

	assert.EqualError(t, SetDateFormat("martian"), "unknown date format 'martian' - available ones are: en_US, iso")
}
