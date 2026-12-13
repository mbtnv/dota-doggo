package format

import "strings"

// The overview and individual cards use the same examples. Bare read-only
// commands keep entity detection. Complete examples are formatted for copying.
type helpEntry struct {
	name, summary string
	args, note    string
	filters       string
	examples      []string
	standalone    bool // Offer a bare command alongside the example.
}

type helpSection struct {
	title   string
	admin   bool
	entries []helpEntry
}

var helpSections = []helpSection{
	{title: "🎮 Матчи и игроки", entries: []helpEntry{
		{name: "players", summary: "Имена, профили и ID игроков в этой теме"},
		{name: "last", summary: "Последние матчи", args: "[число] [игрок]",
			note:     "По умолчанию 5 матчей, можно от 1 до 10. Перед числовым ID укажи количество. В общей карточке видны все участники из этой темы.",
			examples: []string{"3 Max", "5 123456789"}},
		{name: "profile", filters: rollingFilters, summary: "Форма, медаль, соло и пати", args: "[year|lastyear] [фильтры] игрок",
			note:     "Бот сравнит винрейт с предыдущим периодом и покажет до 10 последних результатов в каждом режиме. Для годовой выборки сравнение идёт с предыдущим календарным годом.",
			examples: []string{"Max", "--days=60 --mode=ranked Max"}},
		{name: "heroes", filters: rollingFilters, summary: "Игры, винрейт и KDA по героям", args: "[year|lastyear] [фильтры] игрок",
			examples: []string{"Max", "--mode=turbo 123456789"}},
		{name: "session", filters: rollingFilters, summary: "Последняя сессия каждого игрока", args: "[year|lastyear] [фильтры] [игрок]",
			note:     "Перерыв больше 90 минут начинает новую сессию. Полночь её не прерывает. Каждый режим считается отдельно.",
			examples: []string{"Max", "--mode=normal"}},
	}},
	{title: "🤝 Сравнение и пары", entries: []helpEntry{
		{name: "compare", filters: rollingFilters, summary: "Как играете вместе и друг против друга", args: "[year|lastyear] [фильтры] игрок | игрок",
			note:     "Укажи двух разных игроков. Если в имени есть пробелы, раздели игроков знаком |.",
			examples: []string{"Max Sega", "mid carry | hard support", "--days=90 --mode=ranked Max Sega"}},
		{name: "duos", standalone: true, filters: calendarFilters, summary: "Пары от трёх игр на одной стороне", args: "[период] [фильтры]",
			note:     "По умолчанию за 30 дней. Раскрой пару, чтобы увидеть результаты каждого в остальных матчах. Встречи друг против друга не учитываются.",
			examples: []string{"month", "lastweek --mode=turbo", "year"}},
	}},
	{title: "📊 Отчёты и лидеры", entries: []helpEntry{
		{name: "report", filters: periodFilters, summary: "Итоги темы или одного игрока", args: "период [--mode=режим] [игрок]",
			note:     "Общий отчёт за неделю, месяц или год включает награды. Медаль и показатели игрока видны в подробностях.",
			examples: []string{"week", "yesterday Max", "lastweek --mode=turbo", "year"}},
		{name: "leaders", filters: periodFilters, summary: "Топ-10 по винрейту в каждом режиме", args: "период [--mode=режим]",
			note:     "При равном винрейте бот сравнит число побед, затем число игр.",
			examples: []string{"day", "lastmonth --mode=ranked", "year --mode=ranked"}},
		{name: "wrapped", standalone: true, filters: helpModes, summary: "Итоги года для компании или игрока", args: "[год] [--mode=режим] [игрок]",
			note:     "Без аргументов бот покажет текущий год для всей темы. Перед именем укажи year, lastyear или год цифрами. Общий матч учитывается в сводке один раз.",
			examples: []string{"year Max", "lastyear --mode=turbo", "2026 Max"}},
	}},
	{title: "🏆 Награды и рекорды", entries: []helpEntry{
		{name: "awards", filters: calendarFilters, summary: "Награды за выбранный период", args: "[период] [фильтры]",
			note:     "Без периода берётся текущая неделя. «Турбовоин» достаётся всем, кто сыграл больше всего матчей Turbo. Хватит одной игры. В рейтинге и обычных матчах номинации начинаются с пяти игр. События без наград.",
			examples: []string{"lastweek", "month --mode=turbo", "year"}},
		{name: "records", standalone: true, filters: calendarFilters, summary: "Рекорды со ссылками на матчи", args: "[период] [фильтры]",
			note:     "Без периода берётся вся сохранённая история. При равенстве бот покажет первый матч с этим результатом.",
			examples: []string{"year", "--days=90 --mode=normal"}},
	}},
	{title: "⚙️ Управление темой", admin: true, entries: []helpEntry{
		{name: "track", summary: "Добавить игрока по ID или ссылке", args: "ID или URL [имя]",
			note:     "Имя можно задать при добавлении. Первый опрос сохранит историю без уведомлений.",
			examples: []string{"123456789 Max", "https://www.dotabuff.com/players/123456789 mid carry"}},
		{name: "untrack", summary: "Убрать игрока из темы, сохранив историю", args: "игрок", examples: []string{"Max"}},
		{name: "resync", summary: "Загрузить историю в фоне", args: "[дни] [игрок]",
			note:     "По умолчанию 7 дней для всех игроков. Можно от 1 до 365 дней. Перед числовым ID укажи дни. Результат придёт в эту тему.",
			examples: []string{"30 Max", "7 123456789"}},
		{name: "set_timezone", summary: "Изменить часовой пояс отчётов", args: "часовой пояс",
			note: "Укажи часовой пояс в формате IANA. Изменение действует только в этой теме.", examples: []string{"Europe/Moscow"}},
		{name: "pause", summary: "Приостановить опрос матчей", note: "История, ручные отчёты и автоотчёты останутся доступны."},
		{name: "resume", summary: "Возобновить опрос матчей"},
	}},
	{title: "🛠 Состояние и справка", entries: []helpEntry{
		{name: "status", summary: "Последний опрос, ошибки и расписание темы"},
		{name: "limits", summary: "Остаток запросов к OpenDota за минуту и день"},
		{name: "help", summary: "Подсказка по любой команде", args: "[команда]",
			note:     "Можно вставить команду целиком. Бот покажет только инструкцию.",
			examples: []string{"profile", "/report week", "filters"}},
	}},
}

const helpPeriods = "Текущие периоды — <code>day</code>, <code>week</code>, <code>month</code>, <code>year</code>.<br>Завершённые — <code>yesterday</code>, <code>lastweek</code>, <code>lastmonth</code>, <code>lastyear</code>."
const helpModes = "Выбери один режим или оставь все раздельно.<br><code>--mode=ranked</code> — рейтинг<br><code>--mode=normal</code> — обычные<br><code>--mode=turbo</code> — Turbo<br><code>--mode=event</code> — события"
const helpDays = "<code>--days=30</code> — последние 30 дней. Можно от 1 до 365."
const periodFilters = helpPeriods + "<br>" + helpModes
const rollingFilters = "По умолчанию за 30 дней. Выбери <code>year</code>, <code>lastyear</code> или от 1 до 365 дней, например <code>--days=60</code>.<br>" + helpModes
const calendarFilters = helpPeriods + "<br>Вместо периода можно задать число дней. " + helpDays + "<br>" + helpModes
const helpPlayers = "Используй псевдоним, заданный при добавлении, или ID из /players."
const helpFilters = "<p><b>Порядок аргументов</b><br>После команды укажи период, затем фильтры и игрока, если нужны.<br><code>/report week --mode=turbo Max</code><br><code>/profile --days=60 Max</code></p>" +
	"<p>" + helpPeriods + "<br>Подходят для /report, /leaders, /duos, /awards и /records. <code>year</code> и <code>lastyear</code> также доступны в /profile, /heroes, /session, /compare и /wrapped.</p>" +
	"<p>" + helpDays + " Доступно для /profile, /heroes, /compare, /session, /duos, /awards и /records. Выбери дни или календарный период.</p>" +
	"<p>" + helpModes + "</p>"

// HelpParts always returns a single card, including for unknown queries.
// No user-supplied text is interpolated into the HTML.
func HelpParts(name string, adminCheck bool) ([]string, error) {
	management := "Проверка прав администратора отключена. Нужен Telegram ID отправителя."
	if adminCheck {
		management = "Для администраторов и пользователей из списка доступа."
	}
	body := ""
	switch name {
	case "filters":
		body = "<h2>🎛 Периоды и режимы</h2>" + helpFilters + "<footer>/help — все команды</footer>"
	case "":
		body = helpOverview(management)
	default:
		for _, section := range helpSections {
			for _, entry := range section.entries {
				if entry.name == name {
					body = entry.card(section.admin, management)
				}
			}
		}
		if body == "" {
			body = "<p>Не нашёл такую команду. Попробуй <code>/help profile</code>.</p>" + helpOverview(management)
		}
	}
	part, err := encodeRichPart(body, true)
	if err != nil {
		return nil, err
	}
	return []string{part}, nil
}

func helpOverview(management string) string {
	var b strings.Builder
	b.WriteString("<h2>🐾 dota-doggo · Справка</h2>")
	b.WriteString("<p><b>В группе или теме</b><br>/players — имена и ID<br>/last — 5 последних матчей<br>/session — последние сессии<br>/awards — награды недели</p>")
	b.WriteString("<p>Раскрой раздел и скопируй пример. Вместо Max и Sega укажи псевдонимы или ID из /players.</p>")
	for _, section := range helpSections {
		b.WriteString("<details><summary>" + section.title + "</summary>")
		if section.admin {
			b.WriteString("<p>" + management + " Автоотчёты приходят и на паузе.</p>")
		}
		for _, e := range section.entries {
			example := "/" + e.name
			// These commands work without arguments and aren't in the quick list.
			if e.standalone && len(e.examples) > 0 {
				b.WriteString("<p>" + example + " — " + escape(e.summary) + "<br><code>" + example + " " + escape(e.examples[0]) + "</code></p>")
				continue
			}
			if len(e.examples) > 0 {
				example += " " + e.examples[0]
			}
			if section.admin || len(e.examples) > 0 {
				example = "<code>" + escape(example) + "</code>"
			}
			b.WriteString("<p>" + example + " — " + escape(e.summary) + "</p>")
			if e.name == "compare" {
				b.WriteString("<p>Имена с пробелами раздели знаком |.<br><code>/compare " + escape(e.examples[1]) + "</code></p>")
			}
		}
		b.WriteString("</details>")
	}
	b.WriteString("<details><summary>🎛 Периоды и режимы</summary>" + helpFilters + "</details>")
	b.WriteString("<footer>Подробнее о команде — <code>/help compare</code>. Для фильтров — <code>/help filters</code>. В личке доступны /help и /limits.</footer>")
	return b.String()
}

func (e helpEntry) card(admin bool, management string) string {
	var b strings.Builder
	b.WriteString("<h2><code>/" + e.name + "</code></h2><p>" + escape(e.summary) + "</p>")
	switch {
	case admin:
		b.WriteString("<p>" + management + "</p>")
	case e.name != "help" && e.name != "limits":
		b.WriteString("<p>В группе или теме.</p>")
	}
	if e.args != "" {
		b.WriteString("<p><code>/" + e.name + " " + escape(e.args) + "</code>")
		if strings.Contains(e.args, "[") {
			b.WriteString("<br>Параметры в квадратных скобках можно пропустить.")
		}
		b.WriteString("</p>")
	}
	if e.note != "" {
		b.WriteString("<p>" + escape(e.note) + "</p>")
	}
	for _, example := range e.examples {
		b.WriteString("<p><code>/" + e.name + " " + escape(example) + "</code></p>")
	}
	if e.filters != "" {
		b.WriteString("<p>" + e.filters + "</p>")
	}
	if strings.Contains(e.args, "игрок") {
		b.WriteString("<p>" + helpPlayers + "</p>")
	}
	b.WriteString("<footer>/help — все команды</footer>")
	return b.String()
}
