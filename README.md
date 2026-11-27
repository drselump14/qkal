# qkal

A small ikhal-like calendar TUI for [khal](https://github.com/pimutils/khal)-style vdir calendars:
day, week, month and agenda views, vim keys, and natural-language quick add powered by
[quickcal](https://github.com/drselump14/quickcal)'s parser.

```sh
go install github.com/drselump14/qkal@latest
qkal                 # day view, today
qkal -view agenda    # day | week | month | agenda
qkal -date 2026-12-24
```

qkal does not need the khal program. It reads the calendar folders (vdirs, e.g. synced by
vdirsyncer) listed in a khal-format config: `$QKAL_CONFIG`, else `~/.config/qkal/config`, else
khal's own `~/.config/khal/config`. Optional: `quickcal` for the `n` key (quickcal itself still uses
khal to save).

## Config

Same format and keys as khal's, so you can copy khal's config to `~/.config/qkal/config` and
change what qkal should show differently (e.g. colours):

```ini
[calendars]
  [[work]]
  path = ~/.calendars/work/me@example.com
  color = 172            # khal name ("light green"), CSS name ("tomato"), 0-255, or #rrggbb
  [[holidays]]
  path = ~/.calendars/holidays
  readonly = True        # qkal never writes here

[default]
default_calendar = work

[locale]
firstweekday = 0         # 0 = Monday
```

Without `color`, the vdir's `color` file (vdirsyncer metasync) is used. An event's own `COLOR`
property (RFC 7986) overrides its calendar's colour.

## Views

- **Day**: timeline at 30-minute rows, with overlapping events side by side; a side panel shows a month calendar (days coloured by their events' calendars, like khal), lists
  the day's agenda and the selected event's details (when the terminal is at least 90 columns).
- **Week**: 7 columns with an all-day row and the same timeline; a red line marks now.
- **Month**: a grid with one line per event, in calendar colours, with "+N more" for overflow.
- **Agenda**: a list of events grouped by day (2 weeks back to 2 months ahead), kept centred on the
  selected event.

## Keys

| Key | Action |
|---|---|
| `h` `l` | previous / next day |
| `j` `k` `ctrl+n` `ctrl+p` | next / previous event. Week, agenda: continue into the next day with events. Month: past the cell's last/first event, go to the cell below/above. Day: stays on its day |
| `J` `K` | next / previous week (month view: next / previous month) |
| `H` `L` `[` `]` | previous / next period (day, week or month) |
| `gg` `G` | first / last day of the period |
| `0` `$` | start / end of the week |
| `t` `.` | today |
| `d` `w` `m` `a` · `1`–`4` · `tab` | day / week / month / agenda view (shortcut letter is underlined in the tabs) |
| `ctrl+e` `ctrl+y` `ctrl+d` `ctrl+u` | scroll the timeline |
| `<count>` | repeat a motion: `3l`, `2L` |
| `enter` | open the selected event (month view with no event: open the day) |
| `n` `A` | new event in quickcal, reload when it exits |
| `o` `i` | inline quick add on the cursor day, quickcal syntax (`ctrl+t` cycles calendar, `esc` cancels) |
| `e` | edit the selected event in quickcal (pre-filled; enter saves, `ctrl+q` cancels). Without quickcal, or with `QKAL_EDIT=inline`, on the inline quickcal line |
| `D` `x` | delete the selected event; repeating events ask: this occurrence or all |
| `r` `ctrl+l` | reload |
| `?` · `q` | help · quit |

## Quick add

Same syntax as quickcal (`Lunch 12:30 for 90m at Sushiro /work`, `Gym every mon 7pm`,
`remind 15m`, `:: notes`). Dates are relative to the cursor day: on another day, `3pm` lands on
that day and `tomorrow` means the day after it. The preview shows conflicts with loaded events.

## Reading, creating and editing

qkal works on the `.ics` files directly. On start it parses every file in the calendar folders
(cached by modification time, so `r` and saves only re-read what changed) and expands repeating
events itself: RRULE, RDATE, EXDATE, moved and cancelled occurrences (RECURRENCE-ID). Adds, edits
and deletes write the files in place; vdirsyncer syncs them like any other local change. Read-only
calendars are refused.

- **Add**: quickcal syntax, e.g. `Dentist mon 9:30 for 45m @ Shinjuku remind 15m :: bring card /work`.
  Times are written with the local zone's TZID and a VTIMEZONE.
- **Edit**: `e` opens quickcal in its editor mode (`quickcal --edit TEXT --edit-out FILE`): full
  quickcal UI (vi keys, AI fallback, conflict preview, the edited event itself excluded), and on
  enter quickcal hands the parsed event back as JSON instead of saving; qkal applies it. The inline
  line works the same way: `e` fills it with the event (`Title 2026-11-27 14:00-15:00 @ Place /cal`).
  Only what you change is written: the starting text and your edit are both parsed, and fields
  that come out the same are left alone, so quirks of the parser never rewrite a title by
  accident. Changing `/cal` moves the event to that calendar. Adding `every week`/`remind 10m`
  sets the repeat rule / replaces the alarms.
- **Repeating events**: changing the time moves the whole series by the same amount (exceptions
  move with it). Series with individually changed occurrences can't be retimed here.
- **Delete**: single events are removed; for repeating ones `o` excludes just that occurrence
  (EXDATE) and `a` removes the series.
