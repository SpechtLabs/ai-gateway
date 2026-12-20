package id_test

import (
	"slices"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/id"
)

func TestNew(t *testing.T) {
	t.Parallel()

	before := time.Now().Add(-time.Second)

	made := make([]string, 1000)
	for index := range made {
		made[index] = id.New()
	}

	if !slices.IsSorted(made) || len(slices.Compact(slices.Clone(made))) != len(made) {
		t.Error("the IDs are not in rising order, or one came twice")
	}

	at, timeErr := id.Time(made[0])
	if timeErr != nil || at.Before(before) || at.After(time.Now().Add(time.Second)) {
		t.Errorf("Time(%q) = %v, %v", made[0], at, timeErr)
	}
}

func TestTime(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		text string
		want time.Time
	}{
		{name: "version 7", text: "019b76da-a800-79dd-84e4-61268c8034f5", want: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		{name: "upper case", text: "019B76DA-A800-79DD-84E4-61268C8034F5", want: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		{name: "a random UUID", text: "6f1c1d62-3d53-4a0a-9a59-0d7a8c2d1b11"},
		{name: "no UUID", text: "req_ABC"},
		{name: "empty"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			at, timeErr := id.Time(tc.text)
			if tc.want.IsZero() != (timeErr != nil) || !at.Equal(tc.want) || id.Valid(tc.text) == tc.want.IsZero() {
				t.Errorf("Time(%q) = %v, %v", tc.text, at, timeErr)
			}
		})
	}
}
