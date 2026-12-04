# HEAD

## Operation

- Dependabot opens only security updates, for the actions as well as the
  Go modules; the monthly version updates of the actions are off
  (`.github/dependabot.yml`, docs/release.md).
- `daily.yml` and `monthly.yml` report their start and result to
  Healthchecks.io (secrets `HEALTHCHECKS_DAILY_URL` and
  `HEALTHCHECKS_MONTHLY_URL`), which alerts when a run failed or did not
  happen (docs/operations.md, "Monitoring").

- `jwd refetch` fetches given stations and days of a dataset directory
  again without the crawl state, and `scripts/jwd-refetch.sh` applies it
  to the Hub from a temporary directory, for JMA's announced corrections
  of data older than the monthly run fetches (docs/operations.md,
  "Announced corrections").
- `jwd monthly` and `jwd refetch` refuse a month file of a month the year
  files already hold, and the import refuses files that hold a row twice;
  `jwd-monthly.sh` refuses a work directory that is not empty. A stale
  month file in the work directory had duplicated October in the 2026
  year files on the Hub for about two minutes (2026-12-04, fixed).
- The scripts let variables set in the environment take precedence over
  `.env`; before, `.env` overrode them (e.g. `JWD_EXPORT_DIR`).

## Dataset

- JMA's corrections of the wind direction of 熊谷, 仙台, 室蘭 and 宇都宮
  (announced 2026-11-17 to 12-03, from 2026-08-25) are applied to the
  2026 year file and the November month file.

- The dataset card is shorter: a summary, links to docs/dataset.md, the
  entry point for AI agents (`docs/usage.md`) and the Japanese
  introduction page, one DuckDB example, the credit and license, and the
  column tables folded in a `<details>` block. The quality flags table
  moved to docs/dataset.md.

## Documents

- README is shorter; the crawler reference moved to docs/crawler.md.
- The entry point for AI agents is `docs/usage.md` (raw URL on `main`)
  instead of `llms.txt` on GitHub Pages.
- `site/` has the Japanese introduction page and the example analyses,
  deployed to GitHub Pages by `.github/workflows/pages.yml`.
- README, the dataset card, the agent skill and docs/usage.md ask to use
  the data under PDL 1.0 or CC BY 4.0 (linked) instead of prescribing who
  to name in the credit, and the README states the dataset license.
