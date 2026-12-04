# Dataset definition and update strategy

## What is collected

| | frequency | stations | elements |
|---|---|---|---|
| `daily` | 日別値 | all official + AMeDAS stations | 23 |
| `hourly` | 時別値 | all official + AMeDAS stations | 15 |
| `stations` | station list | 1,678 (2026-11) | |
| `homogeneity_breaks` | changes of 均質番号 | | |

Aggregates over longer periods (5-day, 10-day, monthly, 3-monthly) and
normals (平年値) are not collected: they can be computed from daily
values, and JMA's own monthly values follow statistical rules (e.g. the
quality of a month depends on missing days) that users can apply as needed.
They may be added later as separate configs.

### Daily elements

| column | obsdl | 日本語 | unit | official | AMeDAS |
|---|---|---|---|---|---|
| temperature_mean / _max / _min | 201 / 202 / 203 | 平均・最高・最低気温 | °C | ✓ | ✓ |
| precipitation_total | 101 | 降水量の合計 | mm | ✓ | ✓ |
| precipitation_max_1h / _max_10min | 105 (1 / 10) | 1時間・10分間降水量の最大 | mm | ✓ | ✓ (10 min from 2008–2009) |
| sunshine_duration | 401 | 日照時間 | h | ✓ | ✓ (estimated since 2021-03) |
| solar_radiation_total | 610 | 合計全天日射量 | MJ/m² | ✓ | |
| snow_depth_max / snowfall_total | 501 / 503 | 最深積雪・降雪量合計 | cm | ✓ | snow stations |
| wind_speed_mean | 301 | 平均風速 | m/s | ✓ | ✓ |
| wind_speed_max (+ direction) | 302 | 最大風速 | m/s | ✓ | ✓ |
| wind_gust_max (+ direction) | 304 | 最大瞬間風速 | m/s | ✓ | ✓ |
| wind_direction_mode | 305 | 最多風向 | 16-point | ✓ | ✓ |
| vapor_pressure_mean | 604 | 平均蒸気圧 | hPa | ✓ | humidity stations |
| relative_humidity_mean / _min | 605 / 606 | 平均湿度・最小相対湿度 | % | ✓ | humidity stations |
| local_pressure_mean | 601 | 平均現地気圧 | hPa | ✓ | |
| sea_level_pressure_mean / _min | 602 / 603 | 平均・最低海面気圧 | hPa | ✓ | |
| cloud_cover_mean | 607 | 平均雲量 | 0–10 | ✓ | |
| weather_day / weather_night | 701 / 702 | 天気概況（昼・夜） | text | ✓ | |

### Hourly elements

| column | obsdl | 日本語 | unit | official | AMeDAS |
|---|---|---|---|---|---|
| temperature | 201 | 気温 | °C | ✓ | ✓ |
| precipitation | 101 | 降水量（前1時間） | mm | ✓ | ✓ |
| snowfall / snow_depth | 503 / 501 | 降雪の深さ・積雪の深さ | cm | ✓ | snow stations |
| sunshine_duration | 401 | 日照時間（前1時間） | h | ✓ | ✓ |
| wind_speed (+ direction) | 301 | 風向・風速 | m/s | ✓ | ✓ |
| solar_radiation | 610 | 全天日射量 | MJ/m² | ✓ | |
| local_pressure / sea_level_pressure | 601 / 602 | 現地・海面気圧 | hPa | ✓ | |
| relative_humidity / vapor_pressure / dew_point | 605 / 604 / 612 | 相対湿度・蒸気圧・露点温度 | % / hPa / °C | ✓ | humidity stations |
| weather | 703 | 天気 | code | ✓ | |
| cloud_cover | 607 | 雲量 | 0–10 | ✓ | |
| visibility | 704 | 視程 | km | ✓ | |

Every element has `<column>_quality` (品質情報):

| value | meaning |
|---|---|
| 8 | normal (正常値) |
| 5 | quasi-normal: some source data missing within the allowed range (準正常値) |
| 4 | insufficient data (資料不足値) |
| 2 | questionable (疑問値) |
| 1 | missing (欠測) |
| 0 | not an observed / derived element (観測・統計項目でない) |

Precipitation, snow and sunshine have `<column>_no_phenomenon`
(現象なし情報, official stations only): true means the phenomenon did not
occur, as opposed to a value of 0 with the phenomenon present. Wind maxima and hourly wind have `<column>_direction` and
`<column>_direction_quality`. Cloud cover has `<column>_modifier` (`+`/`-`).
Wind directions: 1 = NNE … 16 = N, 0 = calm.

### Keys and time

- `daily`: (`station_id`, `date`).
- `hourly`: (`station_id`, `date`, `hour`), `hour` = 1..24, value of the
  hour ending at `hour`:00 JST; hour 24 = midnight ending `date` (JMA's
  convention, so that a day is hours 1–24). `datetime_jst` is the end of the
  hour as a naive timestamp.
- Rows where every element has quality 0 (not observed) are omitted, so
  rows exist only within a station's observation period.
- `updated_at` (UTC) is when `jwd` first fetched the row with its current
  values. When a refetch returns a row that differs in any column (value,
  quality, flags), the row gets the time of that fetch; an unchanged row
  keeps its time. So `updated_at` later than the first fetch of a year means
  JMA changed the row afterwards. JMA does not publish when a value was
  changed: the time is when `jwd` noticed it (daily for the last 31 days,
  later for older data; see the daily update).

### Homogeneity

obsdl numbers homogeneity (均質番号) from 1 at the start of each request,
so the numbers cannot be stored as they are when data is fetched in pieces.
Each request starts one day before the stored range (except at
1872-01-01, the first day the service accepts); a change of the number
between consecutive rows is stored as a break (`station_id`, `frequency`,
`element`, `date`, `hour`) in `homogeneity_breaks`. The homogeneity number of
a row is 1 + the number of breaks of its station and element at or before
it.

## Files

```
stations/stations.parquet
daily/year=YYYY/data.parquet        rows before the recent months, sorted by station_id, date
daily/year=YYYY/YYYY-MM.parquet     rows of one recent month
hourly/year=YYYY/data.parquet       the same, sorted by station_id, date, hour
hourly/year=YYYY/YYYY-MM.parquet
homogeneity_breaks/homogeneity_breaks.parquet
manifest.json                       dates covered by the files
README.md                           dataset card (YAML configs for the Hub)
```

The recent months are the month of the day after the latest date and the
month before (on the 1st, after the monthly run, only the month that just
ended has a month file).
Their values are still being revised by JMA, and the current month is
updated every day (by `jwd month`, which needs only the current month
files; see [operations.md](operations.md)). When the latest date reaches
the end of a month, `export` moves the oldest month file into its year file. A
month is never in both a year file and a month file; `daily/*/*.parquet`
reads as one table (the hive key `year` is the directory).

Yearly files keep each file in the order of 10–300 MB, let the Hub's
viewer and SQL console read them, and limit a daily upload to the files of
the changed years (normally only the current year).

Internally `jwd` keeps one Parquet file per (frequency, station, year)
under `chunks/` plus a DuckDB state file. A refetch compares the fetched
rows of a station-year with the stored ones and rewrites the chunk only when
something changed; only then is the year marked for export, so a daily
upload contains the years that really changed. Export concatenates the
chunks of those years.

## Collection

### 1. Initial backfill

1. `stations`: station list (61 requests).
2. `probe`: for each station, the years with data and the observed
   element categories, by requesting four days of every year
   (`interAnnualType=2`, Jan/Apr/Jul/Oct 15th). Hourly coverage is probed
   separately for official stations (their hourly records start later than
   daily ones). Stations whose whole record is shorter than the gap
   between samples could be missed; a station's planned years are widened
   by one year on both sides.
3. `backfill`: one unit is (station, year). Units with the same element
   set are packed into one request up to the size budget; newest years
   first, so recent data becomes usable early. AMeDAS stations are asked
   only for the categories they observe (from `kansoku` and the probe),
   which avoids sending 15 elements for the ~680 rain-only stations.

The backfill is resumable: a station-year is skipped when its chunk covers
the whole year (up to yesterday for the current year); a chunk that starts
on Jan 1 but ends earlier (the current year of an earlier run) is fetched
from its first missing day only.

### 2. Updates

The published dataset is updated daily (current month, `jwd month`) and
monthly (`jwd monthly`), both on GitHub Actions from the files on the Hub,
without the crawl state; see [operations.md](operations.md). In short:

- `month` refetches the last 3 days of the current month every day and
  fills up to 3 missing days before them (JMA restores or corrects recent
  data within days).
- `monthly` refetches from the first day of the month before last to
  yesterday (so a month is fetched again after it ended, then goes into
  its year file), downloads the station list and probes new stations.
  Older years are refetched only for JMA's announced corrections (see
  `correctHistory.json`), with `jwd refetch` for the stations and days
  named ([operations.md](operations.md#announced-corrections-done-by-an-ai-agent-or-a-person)).
- `update` (the earlier daily command) still works with the crawl state:
  the last `-lookback-days` (31) for every active station plus
  `-refresh-jobs` requests of the station-years fetched longest ago.

Rate limits differ between the modes: the backfill is a long, steady run
(tens of thousands of requests over days) and should be run off-peak with
the default interval; `month` is about 64 requests, `monthly` about 260.

### Failure handling

- Too large (error page) or repeated HTTP 500/502/504: the request is split
  (by stations, then by period) and retried, and the request size limit is
  halved for the rest of the run (down to 1,000 cells); planned requests
  above the limit are split before they are sent. The server answers about
  2,500 cells per second and times out after about 60 s, so it slows down
  when busy; halving finds a size that fits without tuning `-budget`.
- Changes of the CSV layout (element or station order, unknown attribute
  columns) abort the run instead of storing misaligned values.
- Every request is logged in the state DB (`requests` table) with its
  status and SHA-256; `-keep-raw` keeps the responses.

### Access restrictions

JMA may tighten access if traffic grows (the page already asks not to put
excessive load with automated tools, and answers HTTP 429 when busy).
`jwd` separates restrictions from ordinary failures:

| detected as | from | behaviour |
|---|---|---|
| rate limited | HTTP 429 / 503, pages with 「アクセスが集中」「混み合」 | double the interval between requests (up to 60 s); wait 1, 2, 4 … up to 30 min (or `Retry-After` if longer) and retry; after `-max-rate-limit-hits` (6) consecutive hits stop with exit code 3 |
| blocked | HTTP 401 / 403 / 451, pages with 「アクセス制限」「アクセスを拒否」, "Request blocked", "Access denied" | no retry; stop with exit code 4 |
| maintenance | page with 「メンテナンス」 | no retry; stop with exit code 5 |
| own quota | `-max-requests-per-24h N` (counted from the request log across runs) | stop before sending with exit code 6 |

The interval is the pause between the end of a response and the next
request. It starts at `-interval` (6 s) and comes down by 0.5 s after 50
successful requests in a row, down to `-min-interval` (3 s); responses
slower than 30 s reset the count (the server is busy). For an hour after a
rate-limited response the interval stays at least 1 s above the interval at
which it happened, so the crawler does not hit the limit again and again.
`access_status.json` keeps the current interval and the last rate limit;
a restart within 24 hours starts from the saved interval when it is longer
than `-interval`, and keeps the hold. Changes are logged as
`slowed_down` / `sped_up` events.

How to notice:

- Log lines (stderr, `slog` text): `level=WARN msg="obsdl access limited" event=rate_limited|slowed_down …`,
  `level=INFO msg="obsdl access recovered"`, `level=ERROR msg="obsdl access restricted" event=blocked|gave_up|maintenance …`,
  with HTTP status, consecutive hits, wait, interval and the server's message.
- `<data-dir>/access_status.json`: `state` = `ok` / `rate_limited` /
  `blocked` / `maintenance` / `quota_exhausted`, `since`, the last event and
  the current interval. Written on every event and at the end of each
  network command; meant for monitoring (e.g. alert when not `ok`).
- `access_events` table in the state DB (every event) and `jwd status`.
- Exit codes 3–6 above (1: other errors, 130: interrupted).

After a block, check the service in a browser and the JMA notices before
resuming, and resume with a longer `-interval` and a
`-max-requests-per-24h` limit. Do not work around a restriction.
