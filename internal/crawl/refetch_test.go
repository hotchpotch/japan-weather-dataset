package crawl

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hotchpotch/japan-weather-dataset/internal/obsdl"
	"github.com/hotchpotch/japan-weather-dataset/internal/store"
)

// runRefetch runs Refetch on dataset with o (Dataset is set) and the source
// answering with table.
func runRefetch(t *testing.T, dataset string, at time.Time, o RefetchOptions, table func(obsdl.TableRequest) *obsdl.Table) (*monthlyRun, error) {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := &monthlyRun{dataset: dataset}
	c := &Crawler{Store: s, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Budget: 100_000, MaxStations: 50,
		Now: func() time.Time { return at }}
	c.fetchFunc = func(_ context.Context, _ string, req obsdl.TableRequest) (*obsdl.Table, int64, error) {
		r.requests = append(r.requests, req.From.Format(time.DateOnly)+".."+req.To.Format(time.DateOnly)+" "+strings.Join(req.Stations, ","))
		return table(req), int64(len(r.requests)), nil
	}
	o.Dataset = dataset
	err = c.Refetch(context.Background(), o)
	r.stats = c.Stats()
	return r, err
}

func answer(v string) func(obsdl.TableRequest) *obsdl.Table {
	return func(req obsdl.TableRequest) *obsdl.Table {
		return fakeTable(req, func(time.Time) string { return v })
	}
}

// A refetch of one station in the year file and the month file replaces
// exactly those rows; the other station, the other days and the file layout
// (the year file, the month files of November and December) stay.
func TestRefetch(t *testing.T) {
	at := time.Date(2026, 12, 4, 6, 0, 0, 0, obsdl.JST)
	ds := partialCopy(t, fullDataset(t, at), 2026)
	o := RefetchOptions{Frequencies: []obsdl.Frequency{obsdl.Daily}, Stations: []string{"a0001"},
		From: day(2026, 8, 25), To: day(2026, 11, 10)}
	r, err := runRefetch(t, ds, at, o, answer("2"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.requests, " "); got != "2026-08-24..2026-11-10 a0001" {
		t.Errorf("requests = %s", got)
	}
	// 08-25..11-10: 7 + 30 + 31 + 10 days; the overlap day is not stored.
	if r.stats != (RunStats{Requests: 1, Rows: 78}) {
		t.Errorf("stats = %+v", r.stats)
	}
	for rel, want := range map[string]bool{
		"daily/year=2026/data.parquet":    true,
		"daily/year=2026/2026-10.parquet": false,
		"daily/year=2026/2026-11.parquet": true,
		"daily/year=2026/2026-12.parquet": true,
	} {
		if exists(ds, rel) != want {
			t.Errorf("%s exists = %v, want %v", rel, !want, want)
		}
	}
	year := "daily/year=2026/data.parquet"
	if n := r.count(t, year, "precipitation_total = 2"); n != 7+30+31 {
		t.Errorf("changed rows in the year file = %d, want 68", n)
	}
	if n := r.count(t, year, "precipitation_total = 2 AND (station_id <> 'a0001' OR date < DATE '2026-08-25')"); n != 0 {
		t.Errorf("rows outside the range changed: %d", n)
	}
	if n := r.count(t, year, "true"); n != 2*304 {
		t.Errorf("rows in the year file = %d, want %d", n, 2*304)
	}
	nov := "daily/year=2026/2026-11.parquet"
	if n := r.count(t, nov, "precipitation_total = 2"); n != 10 {
		t.Errorf("changed rows in November = %d, want 10", n)
	}
	if n := r.count(t, nov, "true"); n != 2*30 {
		t.Errorf("rows in November = %d", n)
	}
	if n := r.count(t, "daily/year=2026/2026-12.parquet", "true"); n != 2*3 {
		t.Errorf("rows in December = %d", n)
	}
}

// A refetch into an earlier year loads and rewrites that year too.
func TestRefetchEarlierYear(t *testing.T) {
	at := time.Date(2026, 12, 4, 6, 0, 0, 0, obsdl.JST)
	ds := partialCopy(t, fullDataset(t, at), 2025, 2026)
	o := RefetchOptions{Frequencies: []obsdl.Frequency{obsdl.Daily}, Stations: []string{"a0002"},
		From: day(2025, 12, 30), To: day(2026, 1, 2)}
	r, err := runRefetch(t, ds, at, o, answer("2"))
	if err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, "daily/year=2025/data.parquet", "precipitation_total = 2"); n != 2 {
		t.Errorf("changed rows in 2025 = %d, want 2", n)
	}
	if n := r.count(t, "daily/year=2026/data.parquet", "precipitation_total = 2"); n != 2 {
		t.Errorf("changed rows in 2026 = %d, want 2", n)
	}
	if n := r.count(t, "daily/year=2025/data.parquet", "true"); n != 2*365 {
		t.Errorf("rows in 2025 = %d", n)
	}
}

func TestRefetchRejects(t *testing.T) {
	at := time.Date(2026, 12, 4, 6, 0, 0, 0, obsdl.JST)
	full := fullDataset(t, at)
	for name, c := range map[string]struct {
		o    RefetchOptions
		want string
	}{
		"unknown station": {RefetchOptions{Stations: []string{"a0001", "s99999"}, From: day(2026, 9, 1), To: day(2026, 9, 2)}, "s99999"},
		"after latest":    {RefetchOptions{Stations: []string{"a0001"}, From: day(2026, 12, 1), To: day(2026, 12, 4)}, "after the latest"},
		"reversed":        {RefetchOptions{Stations: []string{"a0001"}, From: day(2026, 9, 2), To: day(2026, 9, 1)}, "before"},
		"no stations":     {RefetchOptions{From: day(2026, 9, 1), To: day(2026, 9, 2)}, "station"},
	} {
		t.Run(name, func(t *testing.T) {
			ds := partialCopy(t, full, 2026)
			c.o.Frequencies = []obsdl.Frequency{obsdl.Daily}
			r, err := runRefetch(t, ds, at, c.o, answer("2"))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if len(r.requests) != 0 {
				t.Errorf("requests sent: %v", r.requests)
			}
		})
	}
}

// When the source answers without most days of the range, nothing is
// exported unless AllowRowLoss.
func TestRefetchRowLoss(t *testing.T) {
	at := time.Date(2026, 12, 4, 6, 0, 0, 0, obsdl.JST)
	full := fullDataset(t, at)
	empty := func(req obsdl.TableRequest) *obsdl.Table {
		req.To = req.From // only the overlap day
		return fakeTable(req, func(time.Time) string { return "2" })
	}
	o := RefetchOptions{Frequencies: []obsdl.Frequency{obsdl.Daily}, Stations: []string{"a0001"},
		From: day(2026, 9, 1), To: day(2026, 9, 30)}
	ds := partialCopy(t, full, 2026)
	year, _ := os.ReadFile(filepath.Join(ds, "daily/year=2026/data.parquet"))
	_, err := runRefetch(t, ds, at, o, empty)
	if !errors.Is(err, ErrRowLoss) || !strings.Contains(err.Error(), "daily a0001 2026-09: 30 -> 0 rows") {
		t.Fatalf("err = %v, want ErrRowLoss", err)
	}
	if after, _ := os.ReadFile(filepath.Join(ds, "daily/year=2026/data.parquet")); string(after) != string(year) {
		t.Errorf("the year file changed")
	}
	o.AllowRowLoss = true
	r, err := runRefetch(t, ds, at, o, empty)
	if err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, "daily/year=2026/data.parquet", "station_id = 'a0001' AND date BETWEEN DATE '2026-09-01' AND DATE '2026-09-30'"); n != 0 {
		t.Errorf("September rows of a0001 = %d, want 0", n)
	}
}
