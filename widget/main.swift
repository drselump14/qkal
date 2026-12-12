// qkal widget: the calendar on the desktop of every display, under every
// window, laid out like `khal calendar` (the Übersicht khal widget it
// replaces), in kitty's railscasts colours as khal shows them there: three
// months on the left, a week a row, the month named where it starts, ‹ ›
// moving them a month; the agenda on the right, by day, scrolling to the
// day picked; today's and the picked day's events on a tint. Click a day to bring its events up in the
// agenda; click an event or a day's title to open qkal on that day, in
// kitty; + opens qkal's quick add. Drag it by its title anywhere; each
// display's stays where left.
//
// It reads `qkal events --json` (the vdirs only, no network) every 60 s.
// Settings (defaults write local.qkal.widget KEY VALUE):
//   qkal     path of the qkal binary (default: found in PATH dirs)
//   width    the panel's width (default 560)
//   height   the panel's height (default 380)
//   ahead    months fetched after the first shown (default 3)
//   khal_colors  calendars in khal's config colours, as khal shows them
//            (default true; false: qkal's)
//   font     the font (default kitty's, MesloLGS Nerd Font Mono)
//   opacity  the panel's, 0 to 1 (default 0: none, the text on the wallpaper)
import AppKit
import SwiftUI

// MARK: data

struct CalEvent: Decodable, Hashable {
    let time: String
    let title: String
    let cal: String
    let color: String
    let all_day: Bool
    let start: String
    let end: String
    let location: String?
    let repeat_: Bool?
    let alarm: String?
    let online: String?
    let uid: String

    enum CodingKeys: String, CodingKey {
        case time, title, cal, color, all_day, start, end, location, alarm, online, uid
        case repeat_ = "repeat"
    }
}

struct CalDay: Decodable {
    let date: String
    let events: [CalEvent]
}

struct Events: Decodable {
    let today: String
    let first_weekday: Int // 0 Sunday … 6 Saturday
    let days: [CalDay]
}

enum Settings {
    static let d = UserDefaults.standard // the app's own domain: local.qkal.widget
    static func int(_ k: String, _ def: Int) -> Int { let n = d.integer(forKey: k); return n > 0 ? n : def }
    static var width: CGFloat { CGFloat(int("width", 560)) }
    static var height: CGFloat { CGFloat(int("height", 380)) }
    static var ahead: Int { int("ahead", 3) }
    static var khalColors: Bool { d.object(forKey: "khal_colors") == nil || d.bool(forKey: "khal_colors") }
    static var font: String { d.string(forKey: "font") ?? "MesloLGS Nerd Font Mono" }
    static var opacity: CGFloat { d.object(forKey: "opacity") == nil ? 0 : CGFloat(d.double(forKey: "opacity")) }
    static var qkal: String {
        if let p = d.string(forKey: "qkal") { return NSString(string: p).expandingTildeInPath }
        let home = NSHomeDirectory()
        for p in ["/usr/local/bin/qkal", "/opt/homebrew/bin/qkal", home + "/.local/bin/qkal", home + "/go/bin/qkal"]
        where FileManager.default.isExecutableFile(atPath: p) {
            return p
        }
        return "/usr/local/bin/qkal"
    }
    // A GUI app's PATH is bare: vdirsyncer, aichat and kitty live here.
    static let path = ["/opt/homebrew/bin", "/opt/homebrew/sbin", NSHomeDirectory() + "/.nix-profile/bin",
                       NSHomeDirectory() + "/.local/bin", "/usr/local/bin", "/usr/bin", "/bin"].joined(separator: ":")
}

// MARK: dates

let cal: Calendar = {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = .current
    return c
}()

let keyFormat: DateFormatter = {
    let f = DateFormatter()
    f.locale = Locale(identifier: "en_US_POSIX")
    f.timeZone = .current
    f.dateFormat = "yyyy-MM-dd"
    return f
}()

func key(_ d: Date) -> String { keyFormat.string(from: d) }
func date(_ k: String) -> Date? { keyFormat.date(from: k) }
func add(_ days: Int, _ d: Date) -> Date { cal.date(byAdding: .day, value: days, to: d)! }

func fmt(_ d: Date, _ f: String) -> String {
    let x = DateFormatter()
    x.locale = Locale(identifier: "en_US_POSIX")
    x.timeZone = .current
    x.dateFormat = f
    return x.string(from: d)
}

func firstOfMonth(_ d: Date) -> Date { cal.date(from: cal.dateComponents([.year, .month], from: d))! }

// weekStart is the first day of d's week, the week starting on first
// (0 Sunday … 6 Saturday).
func weekStart(_ d: Date, first: Int) -> Date {
    let wd = cal.component(.weekday, from: d) - 1 // 0 Sunday
    return add(-((wd - first + 7) % 7), cal.startOfDay(for: d))
}

// MARK: model

// Jump asks both columns to scroll to a day; n makes each ask new.
struct Jump: Equatable { let day: String; let n: Int }

@MainActor
final class Model: ObservableObject {
    @Published var events: Events?
    @Published var error: String?
    @Published var month: Date = firstOfMonth(Date()) // the first of the months shown
    @Published var selected: String = key(Date())
    @Published var jump = Jump(day: key(Date()), n: 0)
    private var byDay: [String: [CalEvent]] = [:]
    private var timer: Timer?
    private var lastToday = ""

    var today: String { events?.today ?? key(Date()) }
    var firstWeekday: Int { events?.first_weekday ?? 1 }
    func events(on day: String) -> [CalEvent] { byDay[day] ?? [] }

    func start() {
        refresh()
        timer = Timer.scheduledTimer(withTimeInterval: 60, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.refresh() }
        }
    }

    // shown is how many months the calendar shows.
    static let shown = 3

    // range is the days fetched: the months shown, their weeks' days of the
    // months around them, and the agenda's months after.
    var range: (Date, Date) {
        (add(-7, month), cal.date(byAdding: .month, value: max(Settings.ahead, Model.shown) + 1, to: month)!)
    }

    // shows tells whether the calendar shows day d's month.
    func shows(_ d: Date) -> Bool {
        let n = cal.dateComponents([.month], from: month, to: firstOfMonth(d)).month ?? -1
        return n >= 0 && n < Model.shown
    }

    // refresh reads the events again, then scrolls to then, if given.
    func refresh(then: String? = nil) {
        let (from, to) = range
        let shown = month
        Task {
            let (data, why, ok) = await run(Settings.qkal, ["events", "--json", "--from", key(from), "--to", key(to)] + (Settings.khalColors ? ["--khal-colors"] : []))
            guard shown == month else { return } // paged on meanwhile: that page's own refresh wins
            guard ok else {
                error = "qkal events: " + (why.isEmpty ? "failed (\(Settings.qkal))" : why.trimmingCharacters(in: .whitespacesAndNewlines))
                return
            }
            do {
                let ev = try JSONDecoder().decode(Events.self, from: data)
                error = nil
                byDay = Dictionary(ev.days.map { ($0.date, $0.events) }, uniquingKeysWith: { a, _ in a })
                events = ev
                if ev.today != lastToday { // first load, or past midnight: back to today
                    lastToday = ev.today
                    goToday()
                } else if let then {
                    jump = Jump(day: then, n: jump.n + 1)
                }
            } catch {
                self.error = "qkal events: \(error.localizedDescription)"
            }
        }
    }

    func goToday() { show(firstOfMonth(Date()), select: key(Date())) }

    // page moves the months shown n months on, the selection kept when
    // still shown (else today, if shown, else the first month's 1st).
    func page(_ n: Int) {
        let m = cal.date(byAdding: .month, value: n, to: month)!
        let within = { (d: Date) -> Bool in
            let k = cal.dateComponents([.month], from: m, to: firstOfMonth(d)).month ?? -1
            return k >= 0 && k < Model.shown
        }
        let day = [selected, key(Date())].first { date($0).map(within) ?? false } ?? key(m)
        show(m, select: day)
    }

    // select picks a day; one of a month not shown moves the months the
    // least to show it.
    func select(_ day: String) {
        guard let d = date(day) else { return }
        if shows(d) { return show(month, select: day) }
        let f = firstOfMonth(d)
        show(f < month ? f : cal.date(byAdding: .month, value: 1 - Model.shown, to: f)!, select: day)
    }

    func show(_ m: Date, select day: String) {
        selected = day
        if m != month {
            month = m
            refresh(then: day)
        } else {
            jump = Jump(day: day, n: jump.n + 1)
        }
    }

    // agendaDays are the agenda's days: every day fetched with events,
    // and today and the day picked even without (to say so).
    var agendaDays: [CalDay] {
        var days = events?.days ?? []
        for k in Set([today, selected]) where !days.contains(where: { $0.date == k }) {
            days.append(CalDay(date: k, events: []))
        }
        return days.sorted { $0.date < $1.date }
    }

    // open opens qkal on day, in its own kitty window (Terminal without kitty).
    func open(day: String) { terminal("qkal", "exec \(sh(Settings.qkal)) -date \(sh(day))") }
    func quickAdd() { terminal("qkal add", "exec \(sh(Settings.qkal)) add --fit") }
}

func sh(_ s: String) -> String { "'" + s.replacingOccurrences(of: "'", with: "'\\''") + "'" }
func appleScript(_ s: String) -> String {
    "\"" + s.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"") + "\""
}

func terminal(_ title: String, _ cmd: String) {
    let kitty = "/Applications/kitty.app/Contents/MacOS/kitty"
    let p = Process()
    var env = ProcessInfo.processInfo.environment
    env["PATH"] = Settings.path
    env["EDITOR"] = env["EDITOR"] ?? "nvim"
    p.environment = env
    if FileManager.default.isExecutableFile(atPath: kitty) {
        p.executableURL = URL(fileURLWithPath: kitty)
        p.arguments = ["--title=\(title)", "sh", "-c", cmd]
    } else {
        let script = "tell application \"Terminal\" to do script \(appleScript("export PATH=\(sh(Settings.path)); " + cmd))\ntell application \"Terminal\" to activate"
        p.executableURL = URL(fileURLWithPath: "/usr/bin/osascript")
        p.arguments = ["-e", script]
    }
    try? p.run()
}

// run runs a program with args, off the main thread, and gives what it
// printed, what it said on stderr, and whether it succeeded.
func run(_ prog: String, _ args: [String]) async -> (Data, String, Bool) {
    await withCheckedContinuation { cont in
        DispatchQueue.global().async {
            let p = Process()
            p.executableURL = URL(fileURLWithPath: prog)
            p.arguments = args
            var env = ProcessInfo.processInfo.environment
            env["PATH"] = Settings.path
            p.environment = env
            let out = Pipe(), errp = Pipe()
            p.standardOutput = out
            p.standardError = errp
            do {
                try p.run()
                let data = out.fileHandleForReading.readDataToEndOfFile()
                let e = errp.fileHandleForReading.readDataToEndOfFile()
                p.waitUntilExit()
                cont.resume(returning: (data, String(decoding: e, as: UTF8.self), p.terminationStatus == 0))
            } catch {
                cont.resume(returning: (Data(), error.localizedDescription, false))
            }
        }
    }
}

// MARK: look

func hex(_ v: UInt32) -> Color {
    Color(red: Double(v >> 16 & 0xff) / 255, green: Double(v >> 8 & 0xff) / 255, blue: Double(v & 0xff) / 255)
}

// Railscasts, as kitty.conf sets it: the colours khal is seen in.
enum RC {
    static let bg: UInt32 = 0x393939
    static let fg = hex(0xebe7e3)
    static let comment = hex(0x6d7891) // color8
    static let red = hex(0xe36049), green = hex(0xb3cb74), yellow = hex(0xffd080), blue = hex(0x7facca)
    // ansi is the 16 terminal colours, by xterm's RGB of each (what qkal
    // turns khal's colour names and 0-15 into), as kitty shows them.
    static let ansi: [UInt32: UInt32] = [
        0x000000: 0x393939, 0xcd0000: 0xe36049, 0x00cd00: 0xb3cb74, 0xcdcd00: 0xffd080,
        0x0000ee: 0x7facca, 0xcd00cd: 0xc3c2ef, 0x00cdcd: 0x61ac63, 0xe5e5e5: 0xebe7e3,
        0x7f7f7f: 0x6d7891, 0xff0000: 0xd78b42, 0x00ff00: 0xb3cb74, 0xffff00: 0xffd080,
        0x5c5cff: 0xdcd8d3, 0xff00ff: 0xf6f4f1, 0x00ffff: 0xc9a46b, 0xffffff: 0xfaf9f5,
    ]
}

// color is an event's "#rrggbb" as khal in kitty shows it: the 16
// terminal colours (what khal's colour names and 0-15 become) in kitty's
// railscasts, any other as it is; the foreground when it has none.
func color(_ s: String) -> Color {
    guard s.hasPrefix("#"), s.count == 7, let v = UInt32(s.dropFirst(), radix: 16) else { return RC.fg }
    return hex(RC.ansi[v] ?? v)
}

// mono is kitty's font (the system's monospaced one when it is missing).
func mono(_ size: CGFloat, _ weight: Font.Weight = .regular) -> Font {
    hasFont ? Font.custom(Settings.font, size: size).weight(weight) : .system(size: size, weight: weight, design: .monospaced)
}

let hasFont = NSFont(name: Settings.font, size: 12) != nil
    || NSFontManager.shared.availableMembers(ofFontFamily: Settings.font) != nil

let panelRadius: CGFloat = 14
let cellW: CGFloat = 25, cellH: CGFloat = 19, labelW: CGFloat = 32

// MARK: calendar (left)

// MonthColumn is three months, as khal's calendar draws them: a week a
// row, the month named on the week it starts in (the days of the months
// around them faint), with ‹ › to move them a month.
struct MonthColumn: View {
    @ObservedObject var model: Model

    var body: some View {
        let first = model.month
        let last = cal.date(byAdding: .month, value: Model.shown - 1, to: first)!
        let end = add(-1, cal.date(byAdding: .month, value: 1, to: last)!)
        let start = weekStart(first, first: model.firstWeekday)
        let weeks = (cal.dateComponents([.day], from: start, to: end).day ?? 0) / 7 + 1
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 0) {
                Button { model.page(-1) } label: { Image(systemName: "chevron.left").frame(width: labelW, height: cellH) }
                    .buttonStyle(Plain()).help("Previous month")
                Spacer(minLength: 0)
                Text(fmt(first, "MMM") + " – " + fmt(last, cal.component(.year, from: first) == cal.component(.year, from: last) ? "MMM yyyy" : "MMM ''yy"))
                    .font(mono(12, .bold)).foregroundStyle(RC.fg)
                    .onTapGesture { model.goToday() }.help("Back to today")
                Spacer(minLength: 0)
                Button { model.page(1) } label: { Image(systemName: "chevron.right").frame(width: cellW, height: cellH) }
                    .buttonStyle(Plain()).help("Next month")
            }
            .legible()
            HStack(spacing: 0) {
                Color.clear.frame(width: labelW, height: 1)
                ForEach(0..<7, id: \.self) { i in
                    let wd = (model.firstWeekday + i) % 7
                    Text(String(cal.shortWeekdaySymbols[wd].prefix(2)))
                        .font(mono(11)).foregroundStyle(RC.fg)
                        .frame(width: cellW)
                }
            }
            .legible()
            VStack(spacing: 0) {
                ForEach(0..<weeks, id: \.self) { w in
                    let days = (0..<7).map { add(7 * w + $0, start) }
                    HStack(spacing: 0) {
                        // khal's: the month named on the week its 1st is in
                        Text(days.first { cal.component(.day, from: $0) == 1 }.map { fmt($0, "MMM") } ?? "")
                            .font(mono(11)).foregroundStyle(RC.fg)
                            .frame(width: labelW, alignment: .leading)
                            .legible()
                        ForEach(days, id: \.self) { d in
                            DayCell(day: key(d), inMonth: model.shows(d), model: model)
                        }
                    }
                }
            }
        }
        .frame(width: labelW + 7 * cellW)
        .animation(nil, value: model.month)
    }
}

// DayCell is a day as khal's calendar draws it: in its first event's
// calendar colour, today in reverse.
struct DayCell: View {
    let day: String
    let inMonth: Bool
    @ObservedObject var model: Model
    @State private var hover = false

    var body: some View {
        let evs = model.events(on: day)
        let isToday = day == model.today
        let fg: Color = isToday ? hex(RC.bg) : evs.first.map { color($0.color) } ?? RC.fg
        Text(String(Int(day.suffix(2)) ?? 0))
            .font(mono(12, isToday ? .bold : .regular))
            .foregroundStyle(fg)
            .legible(!isToday) // today: crisp, reversed, as in the terminal
            .opacity(inMonth || isToday ? 1 : 0.35)
            .frame(width: cellW - 2, height: cellH - 2)
            .background(RoundedRectangle(cornerRadius: 3).fill(isToday ? RC.fg : Color.white.opacity(hover ? 0.15 : 0)))
            .overlay(RoundedRectangle(cornerRadius: 3).stroke(RC.fg.opacity(day == model.selected && !isToday ? 0.7 : 0), lineWidth: 1))
            .frame(width: cellW, height: cellH)
            .contentShape(Rectangle())
            .background(HoverArea(hover: $hover))
            .onTapGesture { model.select(day) }
            .help(evs.isEmpty ? day : evs.map { "\($0.time) \($0.title)" }.joined(separator: "\n"))
    }
}

extension View {
    // legible shadows text so it reads on any wallpaper. Set on the text
    // itself, not the panel: today's dark number on its light chip came
    // out smudged under it.
    func legible(_ on: Bool = true) -> some View {
        shadow(color: .black.opacity(on ? 0.9 : 0), radius: 2, x: 0, y: 1)
    }
}

struct Plain: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(RC.fg.opacity(configuration.isPressed ? 1 : 0.7))
            .contentShape(Rectangle())
    }
}

// MARK: agenda (right)

// dayTitle is khal's: "Today, 2026-12-10", "Tomorrow, …", "Sat, 2026-12-12".
func dayTitle(_ day: String, today: String) -> String {
    guard let d = date(day), let t = date(today) else { return day }
    switch cal.dateComponents([.day], from: t, to: d).day ?? 99 {
    case 0: return "Today, \(day)"
    case 1: return "Tomorrow, \(day)"
    case -1: return "Yesterday, \(day)"
    default: return fmt(d, "EEE") + ", " + day
    }
}

struct AgendaColumn: View {
    @ObservedObject var model: Model

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView(.vertical) {
                LazyVStack(alignment: .leading, spacing: 3) {
                    ForEach(model.agendaDays, id: \.date) { d in
                        DayBlock(day: d, model: model).id(d.date)
                    }
                    Color.clear.frame(height: Settings.height) // room to bring the last day to the top
                }
            }
            .scrollIndicators(.never)
            .onChange(of: model.jump) { _, j in
                withAnimation(.easeOut(duration: 0.2)) { proxy.scrollTo(j.day, anchor: .top) }
            }
        }
    }
}

// DayBlock is a day of the agenda: its title, then its events. The day
// picked sits on Liquid Glass (macOS 26+; a plain blur before), tinted
// green when it is today; today also gets a green bar on its left edge.
struct DayBlock: View {
    let day: CalDay
    @ObservedObject var model: Model

    var body: some View {
        let picked = day.date == model.selected
        let today = day.date == model.today
        VStack(alignment: .leading, spacing: 1) {
            DayTitle(day: day.date, model: model)
            ForEach(Array(day.events.enumerated()), id: \.offset) { _, e in
                EventRow(event: e, day: day.date, model: model)
            }
            if day.events.isEmpty {
                Text("No events").font(mono(12)).foregroundStyle(RC.comment)
                    .padding(.horizontal, 6).legible()
            }
        }
        .padding(.bottom, 5)
        .padding(.leading, today ? 4 : 0) // room for the bar
        .overlay(alignment: .leading) {
            if today {
                Capsule().fill(RC.green).frame(width: 3).padding(.vertical, 7).padding(.leading, 3)
            }
        }
        .modifier(Glass(on: picked, tint: today ? RC.green : nil))
        .padding(.vertical, picked ? 3 : 0)
    }
}

struct Glass: ViewModifier {
    let on: Bool
    let tint: Color?

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 10, style: .continuous)
        if !on {
            content
        } else if #available(macOS 26.0, *) {
            content.glassEffect(tint.map { Glass.Kind.regular.tint($0.opacity(0.18)) } ?? .regular, in: shape)
        } else {
            content.background(shape.fill(.ultraThinMaterial))
        }
    }
}

@available(macOS 26.0, *)
extension Glass { typealias Kind = SwiftUI.Glass }

struct DayTitle: View {
    let day: String
    @ObservedObject var model: Model
    @State private var hover = false

    var body: some View {
        let isToday = day == model.today
        Text(dayTitle(day, today: model.today))
            .font(mono(12, .bold))
            .foregroundStyle(isToday ? RC.fg : day < model.today ? RC.comment : RC.fg)
            .underline(hover).legible()
            .padding(.top, 5).padding(.horizontal, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            .background(HoverArea(hover: $hover))
            .onTapGesture { model.open(day: day) }
            .help("Open \(day) in qkal")
    }
}

struct EventRow: View {
    let event: CalEvent
    let day: String
    @ObservedObject var model: Model
    @State private var hover = false

    var body: some View {
        let past = day < model.today
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            // khal's agenda_event_format: the whole line in the calendar's colour
            let c = color(event.color)
            Text(event.time).font(mono(12)).foregroundStyle(c)
                .frame(width: event.all_day ? nil : 90, alignment: .leading)
                .fixedSize()
            Text(event.title).font(mono(12)).foregroundStyle(c)
                .lineLimit(1).truncationMode(.tail)
            Text(marks).font(mono(11)).foregroundStyle(c).fixedSize()
            Spacer(minLength: 0)
        }
        .legible().opacity(past ? 0.55 : 1)
        .padding(.vertical, 1).padding(.horizontal, 6)
        .background(RoundedRectangle(cornerRadius: 5).fill(Color.white.opacity(hover ? 0.10 : 0)))
        .contentShape(Rectangle())
        .background(HoverArea(hover: $hover))
        .onTapGesture { model.open(day: day) }
        .help(details)
    }

    // marks are khal's: ⟳ repeats, ⏰ reminds; ▶ an online meeting.
    var marks: String {
        [event.repeat_ == true ? "⟳" : nil, event.alarm?.isEmpty == false ? "⏰" : nil,
         event.online?.isEmpty == false ? "▶" : nil].compactMap { $0 }.joined(separator: " ")
    }

    var details: String {
        var s = "\(event.title)\n\(event.time) · \(event.cal)"
        if let l = event.location, !l.isEmpty { s += "\n\(l)" }
        if let o = event.online, !o.isEmpty { s += "\n\(o)" }
        if let a = event.alarm, !a.isEmpty { s += "\nreminder \(a) before" }
        return s
    }
}

// MARK: panel

struct WidgetView: View {
    @ObservedObject var model: Model

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Image(systemName: "calendar").foregroundStyle(RC.green)
                Text(fmt(Date(), "EEEE, MMMM d")).font(mono(13, .bold)).foregroundStyle(RC.fg)
                let n = model.events(on: model.today).count
                Text(n == 0 ? "· free" : "· \(n) event\(n == 1 ? "" : "s")").font(mono(12)).foregroundStyle(RC.comment)
                Spacer()
                Button { model.goToday() } label: { Text("today").font(mono(10, .semibold)) }
                    .buttonStyle(Chip()).help("Back to today")
                Button { model.quickAdd() } label: { Image(systemName: "plus") }
                    .buttonStyle(.plain).foregroundStyle(.secondary).help("Quick add (qkal add)")
                Button { model.refresh() } label: { Image(systemName: "arrow.clockwise") }
                    .buttonStyle(.plain).foregroundStyle(.tertiary).help("Reload")
            }
            .focusable(false).legible()
            if let e = model.error {
                Text(e).font(mono(11)).foregroundStyle(RC.red).lineLimit(2).legible()
            }
            HStack(alignment: .top, spacing: 10) {
                MonthColumn(model: model)
                Rectangle().fill(Color.white.opacity(0.12)).frame(width: 1)
                AgendaColumn(model: model)
            }
        }
        .padding(.horizontal, 14).padding(.top, 14).padding(.bottom, 10)
        .frame(width: Settings.width, height: Settings.height, alignment: .topLeading)
        .background(DragHandle(tint: Settings.opacity))
        .environment(\.colorScheme, .dark)
    }
}

struct Chip: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .foregroundStyle(RC.fg)
            .padding(.horizontal, 7).padding(.vertical, 2)
            .background(Capsule().fill(Color.white.opacity(configuration.isPressed ? 0.45 : 0.18)))
    }
}

// HoverArea tells when the mouse is over the view, the app active or not
// (SwiftUI's onHover only works in the active app; a widget never is).
struct HoverArea: NSViewRepresentable {
    @Binding var hover: Bool
    final class V: NSView {
        var changed: (Bool) -> Void = { _ in }
        private var timer: Timer?
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if trackingAreas.isEmpty {
                addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseEnteredAndExited, .activeAlways, .inVisibleRect], owner: self))
            }
        }
        override func mouseEntered(with e: NSEvent) {
            changed(true)
            // An exit is lost when the view scrolls or lays itself out
            // again: watch the mouse until it is out.
            timer?.invalidate()
            timer = Timer.scheduledTimer(withTimeInterval: 0.2, repeats: true) { [weak self] t in
                guard let self, self.window != nil else { t.invalidate(); return }
                if !self.inside {
                    t.invalidate()
                    self.changed(false)
                }
            }
        }
        override func mouseExited(with e: NSEvent) {
            if inside { return }
            timer?.invalidate()
            changed(false)
        }
        private var inside: Bool {
            guard let w = window else { return false }
            return visibleRect.contains(convert(w.mouseLocationOutsideOfEventStream, from: nil))
        }
        override func hitTest(_ p: NSPoint) -> NSView? { nil } // clicks go to the row
    }
    func makeNSView(context: Context) -> V { let v = V(); v.changed = { hover = $0 }; return v }
    func updateNSView(_ v: V, context: Context) { v.changed = { hover = $0 } }
}

// DragHandle moves the window when dragged: the panel's title and edges.
// It is filled, barely: the window server lets clicks on fully transparent
// pixels through to the desktop.
struct DragHandle: NSViewRepresentable {
    var tint: CGFloat = 0
    final class V: NSView {
        var tint: CGFloat = 0 { didSet { if tint != oldValue { needsDisplay = true } } }
        override func draw(_ r: NSRect) {
            NSColor(red: 0x39 / 255.0, green: 0x39 / 255.0, blue: 0x39 / 255.0, alpha: max(tint, 0.02)).setFill()
            NSBezierPath(roundedRect: bounds, xRadius: panelRadius, yRadius: panelRadius).fill()
        }
        override var mouseDownCanMoveWindow: Bool { true }
        override func mouseDown(with e: NSEvent) { window?.performDrag(with: e) }
    }
    func makeNSView(context: Context) -> V { let v = V(); v.tint = tint; return v }
    func updateNSView(_ v: V, context: Context) { v.tint = tint }
}

// MARK: window

// Host takes the first click: the widget's app is never active, and a
// click that only activated it would be lost.
final class Host<V: View>: NSHostingView<V> {
    override func acceptsFirstMouse(for e: NSEvent?) -> Bool { true }
}

// DesktopWindow sits on the desktop, under every window, on every Space.
final class DesktopWindow: NSWindow {
    var displayID: CGDirectDisplayID = 0 // the display it belongs to
    var placeKey = ""                    // where its place is kept
    override var canBecomeKey: Bool { true }
}

@main @MainActor
final class App: NSObject, NSApplicationDelegate {
    var windows: [CGDirectDisplayID: DesktopWindow] = [:] // one per display
    let model = Model()

    static func main() {
        // One widget only (a KeepAlive agent's and one opened by hand would
        // each put a window on every display). Exit 0 so the agent does not
        // start it again.
        let me = NSRunningApplication.current
        if let bid = Bundle.main.bundleIdentifier,
           NSRunningApplication.runningApplications(withBundleIdentifier: bid).contains(where: { $0 != me && !$0.isTerminated }) {
            exit(0)
        }
        let app = NSApplication.shared
        let d = App()
        app.delegate = d
        app.setActivationPolicy(.accessory) // no Dock icon, no menu bar
        app.run()
    }

    func applicationDidFinishLaunching(_ n: Notification) {
        layout()
        NotificationCenter.default.addObserver(forName: NSApplication.didChangeScreenParametersNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.layout() }
        }
        // Woken from sleep: the day may have changed.
        NSWorkspace.shared.notificationCenter.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.model.refresh() }
        }
        model.start()
    }

    // layout puts a widget on every display, and takes it off displays gone.
    func layout() {
        var seen = Set<CGDirectDisplayID>()
        for screen in NSScreen.screens {
            guard let id = screen.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? CGDirectDisplayID else { continue }
            seen.insert(id)
            if windows[id] == nil {
                windows[id] = makeWindow(on: screen, id: id)
            }
        }
        for (id, w) in windows where !seen.contains(id) {
            w.orderOut(nil)
            windows[id] = nil
        }
    }

    func makeWindow(on screen: NSScreen, id: CGDirectDisplayID) -> DesktopWindow {
        let host = Host(rootView: WidgetView(model: model))
        let size = NSSize(width: Settings.width, height: Settings.height)
        let window = DesktopWindow(contentRect: NSRect(origin: .zero, size: size),
                                   styleMask: [.borderless], backing: .buffered, defer: false)
        window.contentView = host
        window.isOpaque = false
        window.backgroundColor = .clear
        window.hasShadow = false
        window.level = NSWindow.Level(rawValue: Int(CGWindowLevelForKey(.desktopIconWindow)) + 1)
        window.collectionBehavior = [.canJoinAllSpaces, .stationary, .ignoresCycle]
        window.isMovableByWindowBackground = true
        window.displayID = id
        window.placeKey = placeKey(id)
        let v = screen.visibleFrame
        window.setFrameOrigin(place(window, on: screen, old: [frameName(id)],
                                    dflt: NSPoint(x: v.minX + 100, y: v.minY + 120))) // the khal widget's corner
        keepPlace(window)
        window.orderFront(nil)
        return window
    }

    // frameName is where AppKit's autosave kept a display's widget's
    // place before: read once, to carry it over.
    func frameName(_ id: CGDirectDisplayID) -> String { "qkal-widget-" + (displayUUID(id) ?? "\(id)") }

    // place is where the widget goes on screen: where it was left, from
    // the display's corner (so it holds wherever the display is arranged),
    // kept on the screen; else dflt. A place kept by AppKit's autosave
    // before ("x y w h  screen x y w h", under old) is carried over.
    func place(_ w: DesktopWindow, on screen: NSScreen, old: [String], dflt: NSPoint) -> NSPoint {
        let f = screen.frame, v = screen.visibleFrame, d = UserDefaults.standard
        var p = dflt
        if let kept = d.string(forKey: w.placeKey)?.split(separator: " ").compactMap({ Double($0) }), kept.count == 2 {
            p = NSPoint(x: f.minX + kept[0], y: f.minY + kept[1])
        } else if let o = old.lazy.compactMap({ d.string(forKey: "NSWindow Frame \($0)") }).first?
                    .split(separator: " ").compactMap({ Double($0) }), o.count >= 6 {
            p = NSPoint(x: f.minX + o[0] - o[4], y: f.minY + o[1] - o[5])
        }
        p.x = min(max(p.x, v.minX), v.maxX - w.frame.width)
        p.y = max(min(p.y, v.maxY - w.frame.height), v.minY)
        return p
    }

    // keepPlace keeps each move of w, but only while it is on its own
    // display: a display switched off (or to another computer) has macOS
    // move the widget onto the one left before it is taken away, and
    // AppKit's autosave kept that spot as the gone display's place.
    func keepPlace(_ w: DesktopWindow) {
        NotificationCenter.default.addObserver(forName: NSWindow.didMoveNotification, object: w, queue: .main) { n in
            MainActor.assumeIsolated {
                guard let w = n.object as? DesktopWindow, let sc = w.screen,
                      sc.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? CGDirectDisplayID == w.displayID else { return }
                let f = sc.frame
                UserDefaults.standard.set("\(w.frame.minX - f.minX) \(w.frame.minY - f.minY)", forKey: w.placeKey)
            }
        }
    }

    // placeKey: a display's widget's place, by the display's UUID, which
    // outlives a restart (its CGDirectDisplayID does not).
    func placeKey(_ id: CGDirectDisplayID) -> String {
        "place-" + (displayUUID(id) ?? "\(id)")
    }

    func displayUUID(_ id: CGDirectDisplayID) -> String? {
        guard let uuid = CGDisplayCreateUUIDFromDisplayID(id)?.takeRetainedValue() else { return nil }
        return CFUUIDCreateString(nil, uuid) as String?
    }

}
