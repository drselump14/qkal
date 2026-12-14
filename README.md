# qkal

A small ikhal-like calendar TUI for [khal](https://github.com/pimutils/khal)-style vdir calendars:
day, week, month and agenda views, vim keys, and a natural-language add/edit screen (formerly the
separate quickcal app, now built in).

```sh
go install github.com/drselump14/qkal@latest
qkal                 # day view, today
qkal -view agenda    # day | week | month | agenda
qkal -date 2026-12-24
qkal add             # just the quick-add screen (pop-up / hotkey window)
qkal add --fit       # same, sizing its kitty window (and centring it with yabai)
qkal add --text "gym mon 7pm"     # add screen with the text filled in; closes once added
                     # (--cal NAME: starting calendar, --status TEXT: a message to show; exit status 3: cancelled)
qkal add -n "gym mon 7pm /work"   # dry run: how it parses
qkal add -x "gym mon 7pm /work"   # create directly
qkal events --json   # events by day (default: today and 30 days on); --from / --to YYYY-MM-DD
                     # --khal-colors: calendars in khal's own config colours
```

qkal does not need the khal program. It reads the calendar folders (vdirs, e.g. synced by
vdirsyncer) listed in its config: `$QKAL_CONFIG`, else `~/.config/qkal/config.toml`, else khal's
own `~/.config/khal/config` (khal's format). Optional: [aichat](https://github.com/sigoden/aichat)
for the AI fallback on the add screen and on search (`QUICKCAL_AI=off` disables both).

## Config

`~/.config/qkal/config.toml`. `qkal config init` writes it from your khal config; `qkal config`
prints the file in use.

```toml
default_calendar = "work"
first_weekday = "monday"

[[calendars]]
name = "work"
path = "~/.calendars/work/me@example.com"
color = "#90dbe1"        # khal name ("light green"), CSS name ("tomato"), 0-255, or "#rrggbb"

[[calendars]]
name = "holidays"
path = "~/.calendars/holidays"
color = "#ef0014"
readonly = true          # qkal never writes here
```

Syncing: after each add, edit, delete or paste qkal runs the sync command in the background so
the change reaches the server right away, and `S` runs it by hand. Defaults to
`vdirsyncer -v ERROR sync` when vdirsyncer is installed.

```toml
sync_command  = "vdirsyncer sync calendar"   # any shell command; "" turns syncing off
sync_on_write = false                        # only sync on S
```

Calendars are listed in this order. Without `color`, the vdir's `color` file (vdirsyncer metasync)
is used. An event's own `COLOR` property (RFC 7986) overrides its calendar's colour. Unknown keys
are reported as errors, so typos don't go unnoticed.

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
| `/` | search events (see below); `/` again reopens the last results |
| `n` `A` | new event on the add screen (cursor day; enter saves, `ctrl+q` or `esc esc` goes back) |
| `ctrl+o` | switch between the calendar and the add/edit screen; the draft is kept (works in `qkal add` too) |
| `o` `i` | one-line quick add at the bottom (`ctrl+t` cycles calendar, `esc` cancels) |
| `e` | edit the selected event on the add screen, pre-filled with it |
| `y` `p` | yank the selected event, paste a copy on the cursor day at the same time |
| `Y` | duplicate via the add screen, pre-filled (change the date or details, enter saves) |
| `D` `x` | delete the selected event; repeating events ask: this occurrence or all |
| `r` `ctrl+l` | reload |
| `S` | sync now (runs vdirsyncer, then reloads) |
| `?` · `q` | help · quit |

## Search

`/` lists events from two years back to two years ahead (`ctrl+b` widens the past: 5 years,
10 years, everything, then back to 2), every occurrence of repeating ones
included. Search is local and fuzzy: every word you type has to match the title, attendees
(names or email user parts), place, calendar, notes or call link (`zoom`, `meet`, `online`), either exactly, with a typo or two (`dentsit`, `jakrta`), or as letters in order in the
title (`dnr` → dinner). Results are in date order and the cursor starts on the next upcoming match; when some events
match well, loose matches (letters in order, typos in notes) are left out.
An empty query lists what's coming up.

A date phrase narrows the search to its range, even beyond the two-year window, and shows next to
the count: `today`, `next week`, `last month`, `this year`, `march`, `may 2025`, `2025`,
`2026-03`, `2026-03-05`, in Indonesian (`besok`, `minggu depan`, `bulan lalu`) or Japanese (`先週`,
`来月`, `3月`, `2025年`). Filler words drop out, so `meeting with tanaka last month` looks for
`meeting` and `tanaka` in last month; a date phrase alone lists the whole range.

`↑` `↓` `ctrl+n` `ctrl+p` move, `ctrl+d` `ctrl+u` page. Past 90 columns a side panel shows the
cursor row's full details (place, notes…), like the day view's, so checking an event never means
leaving the list; `enter` still jumps to its day and selects it there. `esc` clears the query, then
closes.

A `ctrl+a` hint offers aichat, same fallback as the add screen (nothing sent until pressed), for
two cases the local match above can't: date wording the parser doesn't cover ("between march and
may", "since 2023", "past 3 months") - masked, only date/range words leave the machine - and a
plain keyword search with no hits at all, where aichat is asked to match titles semantically
("dinner" finding a "BBQ" event). That second case sends the event titles in the search window
as they are (deduped, capped), since matching by meaning needs the real words; nothing else about
the events leaves the machine.

## Add screen

`n` (or `qkal add`) opens the entry screen: type an event the way you'd say it and see a live
preview, conflicts, the month and the day's events. Syntax: `Lunch with Ana 12:30 for 90m at
Sushiro /work`, `Vacation dec 24 - dec 28`, `Gym every mon 7pm until 2027-03-01`, `remind 15m`,
`:: notes`. The input has vi keys (`esc` normal mode, motions, `d`/`c`/`y`, counts, `u`/`ctrl+r`),
`ctrl+t` cycles the calendar and `ctrl+a` sends the text to the AI parser (aichat). Nothing is
sent by itself: when the regex parser likely missed something (e.g. non-English text) a hint
shows exactly what `ctrl+a` would send, and to which model. Only date/time words go out as typed;
every other word is sent as a placeholder (X1, X2…) and put back locally, so names, places and
topics stay on the machine (`QUICKCAL_AI_MASK=off` sends the text as typed). Inside qkal, dates
count from the cursor day: `3pm` lands on that day and `tomorrow` means the day after it.

Japanese and Indonesian date words work too, without the AI: `明日15時 歯医者`,
`来週金曜 14時から16時 定例会議`, `3日後`, `毎週火曜 19時`, `Rapat besok jam 3 sore`,
`jumat minggu depan jam 10.30`, `lusa`. They are rewritten into the English phrases above
before parsing. Add your own, or turn a built-in one off, in `config.toml`:

```toml
[keywords]
"pekan depan"   = "next week"   # any phrase -> English qkal understands
"jam {h} subuh" = "{h}am"       # {name} matches a number and is copied over
"di"            = "at"          # "rapat di kantor" -> location "kantor"
"lusa"          = ""            # "" turns a built-in keyword off
```

Longer phrases win over shorter ones and latin words match whole words only. Quoted text is
always literal, in quick add and edit alike: `"Friday drinks" tomorrow 7pm` or `「月曜会」 来週`
keep the date words in the title. When you edit an event, qkal quotes its title and place for you
if they contain such words.

## Reading, creating and editing

qkal works on the `.ics` files directly. On start it parses every file in the calendar folders
(cached by modification time, so `r` and saves only re-read what changed) and expands repeating
events itself: RRULE, RDATE, EXDATE, moved and cancelled occurrences (RECURRENCE-ID). Adds, edits
and deletes write the files in place; vdirsyncer syncs them like any other local change. Read-only
calendars are refused.

- **Add**: quickcal syntax, e.g. `Dentist mon 9:30 for 45m @ Shinjuku remind 15m :: bring card /work`.
  Times are written with the local zone's TZID and a VTIMEZONE.
- **Edit**: `e` opens the add screen pre-filled with the event (`Title 2026-11-27 14:00-15:00
  every week remind 10m @ Place /cal :: notes`, note lines joined with ` ⏎ `).
  Only what you change is written: the starting text and your edit are both parsed, and fields
  that come out the same are left alone, so quirks of the parser never rewrite a title by
  accident. Changing `/cal` moves the event to that calendar. Adding `every week`/`remind 10m`
  sets the repeat rule / replaces the alarms.
- **Repeating events**: changing the time moves the whole series by the same amount (exceptions
  move with it). Series with individually changed occurrences can't be retimed here.
- **Delete**: single events are removed; for repeating ones `o` excludes just that occurrence
  (EXDATE) and `a` removes the series.

## Desktop widget

`widget/` is a native macOS desktop widget (no Übersicht), laid out like `khal calendar` and in
kitty's railscasts colours as khal shows them there: three months on the left, a week a row with the
month named where it starts, ‹ › moving them a month (their title goes back to today), days in
their events' calendar colours and today in reverse; the agenda
on the right, by day, scrolling. Click a day to bring its events up in the agenda, an event or a
day's title to open qkal on that day in kitty; `+` opens `qkal add --fit`. It reads
`qkal events --json --khal-colors` every minute: calendars take the colours in khal's own config
(`defaults write local.qkal.widget khal_colors -bool false` for qkal's).

```sh
widget/build.sh            # build, install to ~/.local/state/qkal and start
widget/build.sh login      # also start at login
widget/build.sh uninstall
defaults write local.qkal.widget height -int 360   # width, height, ahead (months), opacity (default 0), font, qkal (path)
```
