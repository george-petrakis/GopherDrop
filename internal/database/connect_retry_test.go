package database

import (
	"errors"
	"testing"
	"time"

	"github.com/jinzhu/gorm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errRefused = errors.New("dial tcp 172.18.0.12:5432: connect: connection refused")

// fakeOpen fails the first failures calls, then returns a non-nil *gorm.DB.
func fakeOpen(failures int, calls *int) func() (*gorm.DB, error) {
	return func() (*gorm.DB, error) {
		*calls++
		if *calls <= failures {
			return nil, errRefused
		}
		return &gorm.DB{}, nil
	}
}

func TestOpenWithRetry_SucceedsFirstTime(t *testing.T) {
	calls := 0
	var sleeps []time.Duration
	db, err := openWithRetry(fakeOpen(0, &calls), time.Minute, time.Second, 10*time.Second,
		func(d time.Duration) { sleeps = append(sleeps, d) })
	require.NoError(t, err)
	assert.NotNil(t, db)
	assert.Equal(t, 1, calls)
	assert.Empty(t, sleeps)
}

func TestOpenWithRetry_RecoversWhenDatabaseComesUp(t *testing.T) {
	calls := 0
	var sleeps []time.Duration
	db, err := openWithRetry(fakeOpen(3, &calls), time.Minute, 500*time.Millisecond, 10*time.Second,
		func(d time.Duration) { sleeps = append(sleeps, d) })
	require.NoError(t, err)
	assert.NotNil(t, db)
	assert.Equal(t, 4, calls)
	assert.Equal(t, []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}, sleeps)
}

func TestOpenWithRetry_BackoffIsCapped(t *testing.T) {
	calls := 0
	var sleeps []time.Duration
	_, err := openWithRetry(fakeOpen(6, &calls), time.Hour, time.Second, 4*time.Second,
		func(d time.Duration) { sleeps = append(sleeps, d) })
	require.NoError(t, err)
	assert.Equal(t, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 4 * time.Second,
		4 * time.Second, 4 * time.Second}, sleeps)
}

func TestOpenWithRetry_GivesUpWhenBudgetIsSpent(t *testing.T) {
	calls := 0
	var waited time.Duration
	db, err := openWithRetry(fakeOpen(1000, &calls), 10*time.Second, time.Second, 4*time.Second,
		func(d time.Duration) { waited += d })
	assert.Nil(t, db)
	require.Error(t, err)
	assert.ErrorIs(t, err, errRefused)
	assert.Contains(t, err.Error(), "database unreachable after")
	assert.LessOrEqual(t, waited, 10*time.Second)
	// waits 1+2+4 = 7s; the next 4s wait would exceed the 10s budget, so 4 attempts in all
	assert.Equal(t, 4, calls)
}
