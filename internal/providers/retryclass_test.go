package providers

import (
	"errors"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		err    error
		status int
		want   bool
	}{
		{errors.New("overloaded"), 500, true},
		{errors.New("rate_limit exceeded"), 429, true},
		{errors.New("insufficient_quota"), 429, false},
		{errors.New("invalid_api_key"), 401, false},
		{errors.New("quota exceeded, try again later"), 429, false}, // terminal wins
		{errors.New("connection reset"), 0, true},
		{errors.New("something weird"), 500, true},
		{errors.New("something weird"), 400, false},
	}
	for _, c := range cases {
		if got := ClassifyRetryable(c.err, c.status); got != c.want {
			t.Errorf("ClassifyRetryable(%v, %d) = %v, want %v", c.err, c.status, got, c.want)
		}
	}
}
