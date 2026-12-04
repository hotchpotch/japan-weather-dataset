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
	later := time.Date(2026, 12, 6, 6, 0, 0, 0, obsdl.JST) // yesterday 12-05, the dataset ends 12-03
	for name, c := range map[string]struct {
		o    RefetchOptions
		at   time.Time
		want string
	}{
		"unknown station":  {RefetchOptions{Stations: []string{"a0001", "s99999"}, From: day(2026, 9, 1), To: day(2026, 9, 2)}, at, "s99999"},
		"after yesterday":  {RefetchOptions{Stations: []string{"a0001"}, From: day(2026, 12, 1), To: day(2026, 12, 4)}, at, "after yesterday"},
		"after the latest": {RefetchOptions{Stations: []string{"a0001"}, From: day(2026, 12, 1), To: day(2026, 12, 5)}, later, "after the latest"},
		"reversed":         {RefetchOptions{Stations: []string{"a0001"}, From: day(2026, 9, 2), To: day(2026, 9, 1)}, at, "before"},
		"no stations":      {RefetchOptions{From: day(2026, 9, 1), To: day(2026, 9, 2)}, at, "station"},
	} {
		t.Run(name, func(t *testing.T) {
			ds := partialCopy(t, full, 2026)
			c.o.Frequencies = []obsdl.Frequency{obsdl.Daily}
			r, err := runRefetch(t, ds, c.at, c.o, answer("2"))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if len(r.requests) != 0 {
				t.Errorf("requests sent: %v", r.requests)
			}
		})
	}
}

// Hourly and daily together; repeated stations and frequencies are sent
// once. Rows that did not change keep their updated_at.
func TestRefetchHourly(t *testing.T) {
	at := time.Date(2026, 12, 4, 6, 0, 0, 0, obsdl.JST)
	ds := partialCopy(t, fullDatasetWith(t, at, true), 2026)
	o := RefetchOptions{Frequencies: []obsdl.Frequency{obsdl.Hourly, obsdl.Daily, obsdl.Hourly},
		Stations: []string{"a0002", "a0002"}, From: day(2026, 9, 29), To: day(2026, 9, 30)}
	value := func(req obsdl.TableRequest) *obsdl.Table {
		return fakeTable(req, func(d time.Time) string {
			if d.Equal(day(2026, 9, 30)) {
				return "3" // changed
			}
			return "1" // as before
		})
	}
	// A day later than the backfill, so that new updated_at values differ.
	r, err := runRefetch(t, ds, at.AddDate(0, 0, 1), o, value)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.requests, " "); got != "2026-09-28..2026-09-30 a0002 2026-09-28..2026-09-30 a0002" {
		t.Errorf("requests = %s", got)
	}
	year := "hourly/year=2026/data.parquet"
	if n := r.count(t, year, "precipitation = 3"); n != 24 {
		t.Errorf("changed hourly rows = %d, want 24", n)
	}
	if n := r.count(t, year, "true"); n != 2*304*24 {
		t.Errorf("hourly rows = %d, want %d", n, 2*304*24)
	}
	// The unchanged day keeps the updated_at of the backfill; the changed
	// day gets a newer one.
	if n := r.count(t, year, "station_id = 'a0002' AND date = DATE '2026-09-29' AND updated_at = (SELECT min(updated_at) FROM read_parquet('"+filepath.Join(ds, year)+"'))"); n != 24 {
		t.Errorf("unchanged rows with the old updated_at = %d, want 24", n)
	}
	if n := r.count(t, year, "station_id = 'a0002' AND date = DATE '2026-09-30' AND updated_at > (SELECT min(updated_at) FROM read_parquet('"+filepath.Join(ds, year)+"'))"); n != 24 {
		t.Errorf("changed rows with a new updated_at = %d, want 24", n)
	}
	if n := r.count(t, "daily/year=2026/data.parquet", "precipitation_total = 3"); n != 1 {
		t.Errorf("changed daily rows = %d, want 1", n)
	}
}

// In January the month file of December is still there: its year is
// loaded and kept, not removed.
func TestRefetchJanuary(t *testing.T) {
	built := time.Date(2027, 1, 16, 6, 0, 0, 0, obsdl.JST)
	full := fullDataset(t, built)
	ds := partialCopy(t, full, 2027) // as the script downloads it: all month files, year 2027
	// The script also downloads the year of the oldest month file.
	ds2 := partialCopy(t, full, 2026, 2027)
	if !exists(ds2, "daily/year=2026/2026-12.parquet") {
		t.Fatal("no December month file in the fixture")
	}
	o := RefetchOptions{Frequencies: []obsdl.Frequency{obsdl.Daily}, Stations: []string{"a0001"},
		From: day(2027, 1, 5), To: day(2027, 1, 10)}
	if _, err := runRefetch(t, ds, built, o, answer("2")); err == nil || !strings.Contains(err.Error(), "year file of daily 2026 is missing") {
		t.Fatalf("without the 2026 year file: err = %v", err)
	}
	r, err := runRefetch(t, ds2, built, o, answer("2"))
	if err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, "daily/year=2027/2027-01.parquet", "precipitation_total = 2"); n != 6 {
		t.Errorf("changed rows = %d, want 6", n)
	}
	if n := r.count(t, "daily/year=2026/2026-12.parquet", "true"); n != 2*31 {
		t.Errorf("December rows = %d, want 62", n)
	}
	if n := r.count(t, "daily/year=2026/data.parquet", "true"); n != 2*334 {
		t.Errorf("2026 year file rows = %d, want %d", n, 2*334)
	}
}

// A month file of a month the year files already hold (left from an
// earlier run) is refused before anything is fetched, by monthly and
// refetch.
func TestStaleMonthFile(t *testing.T) {
	at := time.Date(2026, 12, 4, 6, 0, 0, 0, obsdl.JST)
	full := fullDataset(t, time.Date(2026, 11, 20, 6, 0, 0, 0, obsdl.JST)) // October is a month file
	stale, err := os.ReadFile(filepath.Join(full, "daily/year=2026/2026-10.parquet"))
	if err != nil {
		t.Fatal(err)
	}
	ds := partialCopy(t, fullDataset(t, at), 2026) // October is in the year file
	if err := os.WriteFile(filepath.Join(ds, "daily/year=2026/2026-10.parquet"), stale, 0o644); err != nil {
		t.Fatal(err)
	}
	o := RefetchOptions{Frequencies: []obsdl.Frequency{obsdl.Daily}, Stations: []string{"a0001"},
		From: day(2026, 9, 1), To: day(2026, 9, 2)}
	r, err := runRefetch(t, ds, at, o, answer("2"))
	if err == nil || !strings.Contains(err.Error(), "2026-10.parquet is of a month the year files already hold") || len(r.requests) != 0 {
		t.Fatalf("refetch: err = %v, requests %v", err, r.requests)
	}
	m, err := runMonthly(t, ds, at)
	if err == nil || !strings.Contains(err.Error(), "already hold") || len(m.requests) != 0 {
		t.Fatalf("monthly: err = %v, requests %v", err, m.requests)
	}
}

// A dry run sends nothing and leaves the directory as it was.
func TestRefetchDryRun(t *testing.T) {
	at := time.Date(2026, 12, 4, 6, 0, 0, 0, obsdl.JST)
	ds := partialCopy(t, fullDataset(t, at), 2026)
	before := snapshot(t, ds)
	o := RefetchOptions{Frequencies: []obsdl.Frequency{obsdl.Daily}, Stations: []string{"a0001"},
		From: day(2026, 9, 1), To: day(2026, 9, 30), DryRun: true}
	r, err := runRefetch(t, ds, at, o, answer("2"))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.requests) != 0 {
		t.Errorf("requests sent: %v", r.requests)
	}
	if after := snapshot(t, ds); after != before {
		t.Errorf("the directory changed:\n%s\n%s", before, after)
	}
}

// snapshot lists the files of dir with their contents' lengths and bytes.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b.WriteString(rel + " " + string(data) + "\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A refetch of one day that comes back empty removes all rows of that day:
// fewer than checkRowLoss reports, but all of the range.
func TestRefetchShortRangeLoss(t *testing.T) {
	at := time.Date(2026, 12, 4, 6, 0, 0, 0, obsdl.JST)
	ds := partialCopy(t, fullDatasetWith(t, at, true), 2026)
	empty := func(req obsdl.TableRequest) *obsdl.Table {
		req.To = req.From // only the overlap day
		return fakeTable(req, func(time.Time) string { return "2" })
	}
	for _, f := range []obsdl.Frequency{obsdl.Daily, obsdl.Hourly} {
		o := RefetchOptions{Frequencies: []obsdl.Frequency{f}, Stations: []string{"a0001"},
			From: day(2026, 9, 15), To: day(2026, 9, 15)}
		_, err := runRefetch(t, ds, at, o, empty)
		if !errors.Is(err, ErrRowLoss) || !strings.Contains(err.Error(), string(f)+" a0001 2026-09: ") {
			t.Errorf("%s: err = %v, want ErrRowLoss", f, err)
		}
	}
}

func TestCheckRefetchLoss(t *testing.T) {
	sep := day(2026, 9, 1)
	k := func(st string) store.StationMonth { return store.StationMonth{Station: st, Month: sep} }
	got := checkRefetchLoss(obsdl.Daily,
		map[store.StationMonth]int{k("a"): 1, k("b"): 30, k("c"): 1, k("d"): 0},
		map[store.StationMonth]int{k("b"): 0, k("c"): 1})
	want := []string{"daily a 2026-09: 1 -> 0 rows", "daily b 2026-09: 30 -> 0 rows"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("checkRefetchLoss = %q, want %q", got, want)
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
