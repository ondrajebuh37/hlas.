package web

import (
	"fmt"
	"time"
)

// UI strings. Czech and English are complete (a test enforces it); other
// languages fall back along fallbackLang until translated. Legal pages are
// per-country documents and are not part of this catalogue.
var messages = map[string]map[string]string{
	"cs": {
		"slogan":          "Každý má hlas.",
		"skip":            "Přeskočit na obsah",
		"write":           "Napsat",
		"search":          "Hledat",
		"country":         "Země",
		"compose.prompt":  "Co máš na srdci?",
		"compose.text":    "Text",
		"compose.link":    "+ odkaz",
		"compose.linkurl": "Odkaz",
		"compose.nick":    "Přezdívka",
		"compose.anon":    "anonym",
		"compose.hint":    "Bez přezdívky jsi anonymní. Přidej #hashtag, ať příspěvek najdou ostatní.",
		"compose.submit":  "Zveřejnit",
		"compose.title":   "Nový příspěvek",
		"honeypot":        "Nevyplňujte",
		"sort":            "Řazení",
		"sort.nove":       "Nové",
		"sort.relevantni": "Relevantní",
		"sort.top":        "Top",
		"sort.den":        "Dnes",
		"sort.tyden":      "Týden",
		"sort.mesic":      "Měsíc",
		"top.note":        "Jen příspěvky se zveřejněným skóre.",
		"trending":        "Trendy",
		"all":             "Vše",
		"anon":            "anonym",
		"test":            "TEST",
		"vote.up":         "Pro",
		"vote.down":       "Proti",
		"vote.undo":       "zvoleno, stiskem zrušíte",
		"score.hidden":    "Skóre skryto do %d hlasů",
		"score.title":     "%d pro, %d proti",
		"comments.1":      "komentář",
		"comments.few":    "komentáře",
		"comments.many":   "komentářů",
		"more":            "Další akce",
		"share":           "Sdílet",
		"report":          "Nahlásit",
		"delete":          "Smazat",
		"delete.mine":     "Smazat můj příspěvek",
		"delete.confirm":  "Opravdu smazat? Text bude nevratně odstraněn.",
		"removed.mod":     "Odstraněno moderací podle pravidla %s.",
		"removed.author":  "Smazáno autorem.",
		"reasons":         "Odůvodnění",
		"comment":         "Komentář",
		"comment.send":    "Odeslat",
		"comment.prompt":  "Napiš komentář",
		"empty":           "Zatím tu nic není.",
		"empty.write":     "Napiš první příspěvek.",
		"older":           "Starší →",
		"first":           "← Na začátek",
		"nextpage":        "Další →",
		"search.label":    "Hledaný výraz",
		"search.ph":       "Hledat v příspěvcích",
		"search.note":     "Od nejnovějších. Diakritika se nerozlišuje.",
		"search.none":     "Nic nenalezeno.",
		"post":            "Příspěvek",
		"back":            "Zpět",
		"home":            "Na hlavní stránku",
		"error":           "Něco se nepovedlo",
		"offline":         "Jsi offline",
		"offline.text":    "hlas. potřebuje připojení. Až se obnoví, načti stránku znovu.",
		"f.rules":         "Pravidla",
		"f.algo":          "Algoritmus",
		"f.transp":        "Transparentnost",
		"f.privacy":       "Soukromí",
		"f.terms":         "Podmínky",
		"f.operator":      "Provozovatel",
		"f.install":       "Aplikace",
		"f.source":        "Zdrojový kód",
		"f.claim":         "Bez reklam. Bez sledování. Bez profilování.",
		"z.title":         "Vyber zemi",
		"z.src.0":         "Vybráno výchozí nastavení.",
		"z.src.1":         "Vybráno podle tvé volby.",
		"z.src.2":         "Vybráno podle polohy (jen pro tuto volbu, nic se neukládá).",
		"z.src.3":         "Vybráno podle jazyka prohlížeče.",
		"z.soon":          "připravujeme",
		"z.current":       "aktuální",
		"z.note":          "Každá země má vlastní prostor a vlastní značku. Poloha slouží jen k předvýběru země a nikam se neukládá. Tvoje volba se uloží do cookie.",
		"ago.now":         "teď",
		"ago.min":         "%d min",
		"ago.h":           "%d h",
		"ago.y":           "včera",
		"appeal":          "Požádat o přezkum",
		"paging":          "Stránkování",
		"comments.older":  "Starší komentáře (%d) nejsou zobrazeny.",
	},
	"en": {
		"slogan":          "Everyone has a voice.",
		"skip":            "Skip to content",
		"write":           "Write",
		"search":          "Search",
		"country":         "Country",
		"compose.prompt":  "What's on your mind?",
		"compose.text":    "Text",
		"compose.link":    "+ link",
		"compose.linkurl": "Link",
		"compose.nick":    "Nickname",
		"compose.anon":    "anonymous",
		"compose.hint":    "Without a nickname you are anonymous. Add a #hashtag so others can find it.",
		"compose.submit":  "Post",
		"compose.title":   "New post",
		"honeypot":        "Leave empty",
		"sort":            "Sort",
		"sort.nove":       "New",
		"sort.relevantni": "Relevant",
		"sort.top":        "Top",
		"sort.den":        "Today",
		"sort.tyden":      "Week",
		"sort.mesic":      "Month",
		"top.note":        "Only posts with a public score.",
		"trending":        "Trending",
		"all":             "All",
		"anon":            "anonymous",
		"test":            "TEST",
		"vote.up":         "Up",
		"vote.down":       "Down",
		"vote.undo":       "selected, press again to undo",
		"score.hidden":    "Score hidden until %d votes",
		"score.title":     "%d up, %d down",
		"comments.1":      "comment",
		"comments.few":    "comments",
		"comments.many":   "comments",
		"more":            "More actions",
		"share":           "Share",
		"report":          "Report",
		"delete":          "Delete",
		"delete.mine":     "Delete my post",
		"delete.confirm":  "Really delete? The text will be erased permanently.",
		"removed.mod":     "Removed by moderators under rule %s.",
		"removed.author":  "Deleted by the author.",
		"reasons":         "Statement of reasons",
		"comment":         "Comment",
		"comment.send":    "Send",
		"comment.prompt":  "Write a comment",
		"empty":           "Nothing here yet.",
		"empty.write":     "Write the first post.",
		"older":           "Older →",
		"first":           "← Back to start",
		"nextpage":        "Next →",
		"search.label":    "Search term",
		"search.ph":       "Search posts",
		"search.note":     "Newest first. Accents are ignored.",
		"search.none":     "Nothing found.",
		"post":            "Post",
		"back":            "Back",
		"home":            "Home",
		"error":           "Something went wrong",
		"offline":         "You are offline",
		"offline.text":    "This site needs a connection. Reload once you are back online.",
		"f.rules":         "Rules",
		"f.algo":          "Algorithm",
		"f.transp":        "Transparency",
		"f.privacy":       "Privacy",
		"f.terms":         "Terms",
		"f.operator":      "Operator",
		"f.install":       "App",
		"f.source":        "Source code",
		"f.claim":         "No ads. No tracking. No profiling.",
		"z.title":         "Choose a country",
		"z.src.0":         "Default selection.",
		"z.src.1":         "Selected by your choice.",
		"z.src.2":         "Selected by location (only for this choice, nothing is stored).",
		"z.src.3":         "Selected by browser language.",
		"z.soon":          "coming soon",
		"z.current":       "current",
		"z.note":          "Each country has its own space and brand. Location is only used to pre-select the country and is never stored. Your choice is saved in a cookie.",
		"ago.now":         "now",
		"ago.min":         "%d min",
		"ago.h":           "%d h",
		"ago.y":           "yesterday",
		"appeal":          "Request a review",
		"paging":          "Pagination",
		"comments.older":  "%d older comments are not shown.",
	},
	"sk": {
		"slogan":         "Každý má hlas.",
		"write":          "Napísať",
		"search":         "Hľadať",
		"country":        "Krajina",
		"compose.prompt": "Čo máš na srdci?",
		"compose.submit": "Zverejniť",
		"sort.nove":      "Nové",
		"z.soon":         "pripravujeme",
	},
	"pl": {
		"slogan":         "Każdy ma głos.",
		"write":          "Napisz",
		"search":         "Szukaj",
		"country":        "Kraj",
		"compose.prompt": "Co ci leży na sercu?",
		"compose.submit": "Opublikuj",
		"sort.nove":      "Nowe",
		"z.soon":         "wkrótce",
	},
	"de": {
		"slogan":         "Jede Stimme zählt.",
		"write":          "Schreiben",
		"search":         "Suchen",
		"country":        "Land",
		"compose.prompt": "Was liegt dir auf dem Herzen?",
		"compose.submit": "Veröffentlichen",
		"sort.nove":      "Neu",
		"z.soon":         "demnächst",
	},
}

var fallbackLang = map[string]string{"sk": "cs", "pl": "en", "de": "en", "cs": "en"}

// tr looks a key up along the fallback chain. A missing key renders as the
// key itself so it is visible in screenshots and caught by tests.
func tr(lang, key string) string {
	for l := lang; l != ""; l = fallbackLang[l] {
		if v, ok := messages[l][key]; ok {
			return v
		}
		if l == "en" {
			break
		}
	}
	return key
}

func trf(lang, key string, args ...any) string { return fmt.Sprintf(tr(lang, key), args...) }

// plural picks the Czech/Slovak plural form (1 / 2–4 / 5+). English uses
// the same keys with identical few/many strings. Polish (12–14 → many)
// needs its own rule once it is translated.
func plural(lang string, n int, base string) string {
	switch {
	case n == 1:
		return tr(lang, base+".1")
	case n >= 2 && n <= 4:
		return tr(lang, base+".few")
	}
	return tr(lang, base+".many")
}

func (s *Server) agoIn(lang string, t time.Time) string {
	d := s.now().Sub(t)
	switch {
	case d < time.Minute:
		return tr(lang, "ago.now")
	case d < time.Hour:
		return trf(lang, "ago.min", int(d.Minutes()))
	case d < 24*time.Hour:
		return trf(lang, "ago.h", int(d.Hours()))
	}
	// "yesterday" means the previous calendar day in Prague, not 24–48 h ago.
	ty, tm, td := t.In(prague).Date()
	yy, ym, yd := s.now().In(prague).AddDate(0, 0, -1).Date()
	if ty == yy && tm == ym && td == yd {
		return tr(lang, "ago.y")
	}
	if lang == "en" {
		return t.In(prague).Format("2 Jan 2006")
	}
	return t.In(prague).Format("2. 1. 2006")
}
