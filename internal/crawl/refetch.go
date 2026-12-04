package crawl

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hotchpotch/japan-weather-dataset/internal/export"
	"github.com/hotchpotch/japan-weather-dataset/internal/obsdl"
	"github.com/hotchpotch/japan-weather-dataset/internal/store"
)

// RefetchOptions configures Refetch.
type RefetchOptions struct {
	// Dataset is a dataset directory with stations/stations.parquet,
	// homogeneity_breaks/homogeneity_breaks.parquet, manifest.json, all
	// month files and the year files from the year of From to the year of
	// yesterday; typically downloaded from the Hub.
	Dataset     string
	Frequencies []obsdl.Frequency
	Stations    []string
	// From and To are the first and the last day fetched again.
	From, To time.Time
	// AllowRowLoss exports even when the refetch removed many rows of a
	// station-month (see checkRowLoss), e.g. when JMA withdrew the data.
	AllowRowLoss bool
	DryRun       bool
}

// checkRefetchLoss is checkRowLoss plus the station-months that lost all
// their rows in the range: a refetch of a few days removes fewer rows than
// checkRowLoss reports.
func checkRefetchLoss(f obsdl.Frequency, before, after map[store.StationMonth]int) []string {
	lost := checkRowLoss(f, before, after)
	seen := map[string]bool{}
	for _, l := range lost {
		seen[l] = true
	}
	for k, n := range before {
		if n > 0 && after[k] == 0 {
			l := fmt.Sprintf("%s %s %s: %d -> 0 rows", f, k.Station, k.Month.Format("2006-01"), n)
			if !seen[l] {
				lost = append(lost, l)
			}
		}
	}
	sort.Strings(lost)
	return lost
}

// unique returns the values in their first order without repeats.
func unique[T comparable](in []T) []T {
	var out []T
	seen := map[T]bool{}
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// refetchLoadFrom is the first day whose year Refetch loads: the year of
// from, or the year of the oldest month file when that is earlier (in
// January, the month files of December are still there; without its year
// the export would remove that year's directory).
func refetchLoadFrom(dir string, from time.Time) (time.Time, error) {
	out := from
	for _, f := range []obsdl.Frequency{obsdl.Daily, obsdl.Hourly} {
		months, err := export.MonthFiles(dir, f)
		if err != nil {
			return out, err
		}
		for m := range months {
			if m.Before(out) {
				out = m
			}
		}
	}
	return out, nil
}

// Refetch fetches the given stations and days again, without the crawl
// state (like Monthly): for corrections that JMA made to data older than
// the monthly run fetches again (データ修正のお知らせ, correctHistory.json).
//
//  1. load the stations, the homogeneity breaks and the files of the years
//     from the year of o.From (or of the oldest month file, if earlier) to
//     the year of yesterday from o.Dataset into c.Store (a fresh, temporary
//     state directory); a month file of a month the year files already
//     hold, or a row key in two files, is an error;
//  2. refetch o.From..o.To of o.Stations, all elements of each station
//     (rows that did not change keep their updated_at);
//  3. stop with ErrRowLoss when the refetch removed many rows of a
//     station-month or all its rows in the range (checkRefetchLoss), unless
//     o.AllowRowLoss;
//  4. export into o.Dataset as the monthly run does: the changed years and
//     the years of the recent months (on the 1st, before the monthly run,
//     this already moves the month before last into its year file, as an
//     export on any later day of the month would; the monthly run still
//     fetches it again), stations, homogeneity breaks, the dataset card and
//     manifest.json.
//
// The days must not be later than the latest date of the dataset: newer
// days are the job of the daily run. Files of other years are neither
// needed nor touched. A failure before the export leaves o.Dataset as it
// was.
func (c *Crawler) Refetch(ctx context.Context, o RefetchOptions) error {
	o.Stations, o.Frequencies = unique(o.Stations), unique(o.Frequencies)
	if len(o.Stations) == 0 {
		return errors.New("refetch needs at least one station")
	}
	if len(o.Frequencies) == 0 {
		return errors.New("refetch needs at least one frequency")
	}
	if o.To.Before(o.From) {
		return fmt.Errorf("refetch: -to %s is before -from %s", o.To.Format(time.DateOnly), o.From.Format(time.DateOnly))
	}
	yesterday := c.Yesterday()
	if o.To.After(yesterday) {
		return fmt.Errorf("refetch: -to %s is after yesterday (%s)", o.To.Format(time.DateOnly), yesterday.Format(time.DateOnly))
	}
	loadFrom, err := refetchLoadFrom(o.Dataset, o.From)
	if err != nil {
		return err
	}
	if err := c.loadDataset(ctx, o.Dataset, loadFrom, yesterday); err != nil {
		return err
	}
	all, err := c.Store.Stations(ctx)
	if err != nil {
		return err
	}
	byID := map[string]*store.StationRow{}
	for _, st := range all {
		byID[st.ID] = st
	}
	var stations []*store.StationRow
	var unknown []string
	for _, id := range o.Stations {
		if st := byID[id]; st != nil {
			stations = append(stations, st)
		} else {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("refetch: stations not in stations.parquet: %s", strings.Join(unknown, ","))
	}
	var jobs []job
	before := map[obsdl.Frequency]map[store.StationMonth]int{}
	for _, f := range o.Frequencies {
		latest, ok, err := c.Store.LastChunkDate(ctx, f)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("refetch: the dataset has no %s rows", f)
		}
		if o.To.After(latest) {
			return fmt.Errorf("refetch: -to %s is after the latest %s date of the dataset (%s); newer days are fetched by the daily run",
				o.To.Format(time.DateOnly), f, latest.Format(time.DateOnly))
		}
		if before[f], err = c.Store.MonthRows(ctx, f, o.From, o.To); err != nil {
			return err
		}
		var units []unit
		for _, st := range stations {
			units = append(units, unit{station: st.ID, elements: elementsFor(f, st)})
		}
		jobs = append(jobs, c.pack("refetch", f, units, o.From, o.To, withOverlap)...)
	}
	c.Log.Info("refetch plan", "from", o.From.Format(time.DateOnly), "to", o.To.Format(time.DateOnly),
		"stations", strings.Join(o.Stations, ","), "requests", len(jobs))
	if o.DryRun {
		return c.execute(ctx, jobs, 0, true)
	}
	if err := c.runJobs(ctx, jobs); err != nil {
		return err
	}
	var lost []string
	for _, f := range o.Frequencies {
		after, err := c.Store.MonthRows(ctx, f, o.From, o.To)
		if err != nil {
			return err
		}
		lost = append(lost, checkRefetchLoss(f, before[f], after)...)
	}
	if len(lost) > 0 {
		if !o.AllowRowLoss {
			return fmt.Errorf("%w (%d station-months; nothing exported; check the source, then rerun, or pass -allow-row-loss): %s",
				ErrRowLoss, len(lost), strings.Join(lost, ", "))
		}
		c.Log.Warn("refetch removed rows", "station_months", len(lost), "lost", lost)
	}
	return (&export.Exporter{Store: c.Store, Out: o.Dataset, Log: c.Log}).Run(ctx)
}
