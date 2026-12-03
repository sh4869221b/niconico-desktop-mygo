# Retaining the longest MF playback gaps

This diagnostic branch combines the [normal signed-in startup procedure](mf-signed-in-1080p.md) with [same-texture renderer evidence](mf-keyed-mutex.md). Both procedures use the existing player. The trigger remains a gap of at least 100 ms between consecutive successful Present calls on the same renderer in the 2:00–12:00 warm interval.

The four context slots have fixed rules that apply before any measurements:

- Two slots retain the longest remaining distinct gaps. A longer gap displaces the shortest ranked gap. An earlier gap wins a duration tie.
- One slot retains the first gap from 100 ms to under 150 ms with available leading history. The last slot does the same from 150 ms to under 250 ms. These slots preserve examples at shorter durations. An unused slot stays empty.

Each window keeps the gap with 250 ms of recorder history on either side, using the existing bounded event ring. A window keeps its rank even if the ring overwrote the leading history, playback ended before the trailing margin or an overlapping stage was still in flight. In these cases the report gives the reason and leaves the signature `unknown`. It never replaces missing context with rows from a displaced gap. Context is an app-side record of observed call boundaries. It cannot identify GPU ownership, visible display time or the audio device clock.

`measurement.warm_120_to_720.warm_present_context` reports all trigger counts, the counts in the two shorter bands and the 250 ms-and-up band, the number of omitted windows and the number of ranked replacements. The detailed windows are ordered by duration and then by time. Their `selection` field identifies how they were retained. Rank and duration bands describe which examples were saved. Use the all-trigger counts to describe frequency.

On a future authorized measurement, check `complete` and join the longest window's writer rows to the matching texture's renderer acquire and release results. A prior software-observed release with S_OK can separate an outstanding renderer call from delay after the release boundary. It cannot decide between pending GPU work, runtime or driver wait, and thread descheduling. Check a retained shorter window separately for an MF transfer or other delay. Keep the receipts on the test host and report only aggregate timings, HRESULTs, observed renderer state and context completeness.
