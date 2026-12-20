---
id: T91
title: a click on a select option in WebKit is lost now and then in the end-to-end tier
state: done
severity: medium      # a red required gate holds every pull request, Renovate's automerge among them
security: none
threat:
urgency: next         # rule 3: severity medium and the trigger live on the runner pool
effort: M
filed-from: the dependency update of 2026-12-20, run 50570841191 of its pull request
opened: 2026-12-20
decided: 2026-12-20
done: 2026-12-20
shipped: the end-to-end suite runs with reduced motion, so PrimeNG plays no overlay animation (ADR 0056 D7 as amended 2026-12-20)
---

## Current state

In WebKit, on the `self-hosted` runner pool (two workers, pods of one requested CPU), a click on an
option of a PrimeNG `p-select` overlay is lost now and then. Run 50570841191, the end-to-end job of
the dependency update, failed two of 106 tests that way, and `main`'s run after the merge a third;
all three passed in two local runs of the whole suite with four workers the same day:

- [`conversation.spec.ts`](../../frontend/e2e/conversation.spec.ts), `webkit-light`: the click on
  the option `blocks` of the relation kind waited sixty seconds — "element is not stable", then
  "`<div … data-pc-name="pcoverlay" class="p-component p-overlay">` intercepts pointer events", then
  "element was detached from the DOM", until the test's timeout.
- [`filters.spec.ts`](../../frontend/e2e/filters.spec.ts), `webkit-light`: the option of the saved
  filter was clicked, and the search box stayed empty (`toHaveValue('export')` received `""`), so
  the selection did not reach the page.
- [`dashboard.spec.ts`](../../frontend/e2e/dashboard.spec.ts), `webkit-dark`, in `main`'s run
  50572531823 of the merged update: the option `OPEN · Open to all` of the project filter was
  clicked, and the address kept no `?project=OPEN`, so again the selection did not reach the page.

The overlay's motion (`@primeuix/motion` 1.0.0) is the same before and after the update; the
earlier runs of 2026-12-15 to 2026-12-19 failed `conversation` and `filters` in WebKit too, then
mostly at the thirty-second test timeout, which hid where they waited. Not known yet whether a
person clicking during the overlay's entry loses the click the same way, or only Playwright does.

## Cause

An option of an overlay that enters with its animation moves; on the loaded pool WebKit's click
waited for it to hold still, Playwright's retries scrolled the page, and PrimeNG's overlay closes on
a scroll of the page (`ConnectedOverlayScrollHandler`), so the option was detached and the click
lost. With reduced motion PrimeNG plays no animation and the option holds still. Measured locally in
WebKit, the three tests eight times each in both schemes: sixteen of 48 failed with twelve workers
before and none that way after; with six workers under a CPU load, two of 48 before and none after.
