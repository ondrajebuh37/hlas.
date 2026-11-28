# Design

> Specifikace vznikla z rešerše trendů 2025–26 a referenčních produktů (zdroje níže) a je implementována v `internal/web/static/style.css` a šablonách.

## Principy

1. **Typografie je rozhraní.** Žádné boxy ani karty, hierarchie jen velikostí, řezem a šedí.
2. **Od všeho jedno.** Jedna hlavní akce (Napsat), jedno řazení, jedno menu u příspěvku (⋯).
3. **Tečka je značka.** `hlas.` obří a těžké; tečka se vrací jako jediný značkový prvek (čtverec u aktuální země, zakončení sloganu i patičky).
4. **Poctivé a neutrální.** Žádná barva = žádné stranické barvy. Hashtagy řazené jen čísly.
5. **Rychlé všude.** Bez JS, bez fontů, bez obrázků v rozhraní.

**Marketing:** obří wordmark + „Každý má hlas.“ jsou sdílitelný vizuál sám o sobě. Stejné rozložení funguje pro `vote.`, `wahl.`, `głos.` — značka je doslova šablona; mění se jen slovo.

## Tokeny

| Token | Světlý | Tmavý | Použití |
|---|---|---|---|
| `--bg` | `#fff` | `#0a0a0a` | pozadí |
| `--fg` | `#0a0a0a` | `#f2f2f2` | text |
| `--mut` | `#5e5e5e` (6,4:1) | `#a0a0a0` (7,6:1) | metadata |
| `--line` | `#e6e6e6` | `#232323` | dělicí linky (dekorativní) |
| `--ctl` | `#8c8c8c` (3,3:1) | `#6e6e6e` (3,6:1) | okraje ovládacích prvků |

Mezery `--s1…--s8` (0,25–4,5 rem). Typografie `--t-xs` 13 px … `--t-wm` = `clamp(4.5rem, 1rem + 17vw, 9rem)` (wordmark, řez 900, prostrkání −0,055 em). Zaoblení jen u „pilulek“ (999px), jinak 0. Žádné stíny, přechody ani animace (kromě 1px posunu při stisku, vypnutého při `prefers-reduced-motion`).

## Rozložení

| Šířka | Sloupec | Poznámka |
|---|---|---|
| telefon 320–599 | 100 % − okraje 16 px | chipy trendů se posouvají vodorovně |
| tablet 600–1023 | 38 rem (~65 znaků) | víc vzduchu mezi příspěvky |
| desktop 1024–1919 | 38 rem na střed | prázdný prostor je design; žádný pravý panel |
| TV ≥ 1920 | totéž, `html{font-size:150%}`; ≥ 2880 px 200 % | silnější focus ring (4 px), jeden sloupec pro D-pad |

## Komponenty

- **Hlavička:** wordmark vlevo · vlajka uprostřed (odkaz na výběr země) · hledání + „Napsat“ vpravo. Na úvodní stránce je wordmark plakátový na samostatném řádku se sloganem.
- **Trendy:** řada chipů `#ANO #ODS …`, pořadí = počet příspěvků za 7 dní, bez čísel.
- **Psaní:** „Co máš na srdci?“ jako pilulka (`<details>`, funguje bez JS), po otevření textové pole, přezdívka, odkaz, Zveřejnit.
- **Řazení:** segmentovaná pilulka Nové · Relevantní · Top; u Top podvolba Dnes / Týden / Měsíc.
- **Příspěvek:** metadata, text, akce: ▲ skóre ▼ · komentáře · ⋯ (Sdílet, Nahlásit). Skryté skóre = „·“ s popisem „Skóre skryto do N hlasů“.

## Postup (jak design dělá agent)

1. Tokeny před komponentami. 2. Pevná typografická škála. 3. Sémantické HTML, ověřit bez JS. 4. Mobile-first. 5. Screenshoty 320/390/768/1280/1920/3840 v obou režimech (`tests/e2e/e2e.js`). 6. Kritika podle checklistu níže. 7. Oprava tří nejhorších problémů, max. 2–3 kola. 8. Kontrola velikosti CSS (gzip).

## Checklist kritiky screenshotu

1. Je wordmark první a text příspěvků druhý, nic dalšího nesoutěží?
2. Nad prvním příspěvkem na 390 px nejvýš 5 prvků?
3. Barva, stín, přechod nebo zaoblená karta mimo pilulky? Odstranit.
4. Řádky ≤ ~70 znaků, žádný vodorovný posun na 320 px?
5. Dotykové cíle ≥ 44 px?
6. Viditelný focus a logické pořadí Tab / D-pad?
7. Kontrast v obou režimech (text ≥ 4,5:1, ovládání ≥ 3:1)?
8. Bez JS: psát, hlasovat, ⋯, řadit, změnit zemi?
9. Z 3 m na TV čitelné metadata i „·“?
10. CSS ≤ 6 kB gzip, žádné požadavky na fonty?
11. Funguje značka i jako `vote.` / `głos.`?
12. Nevypadá to jako generická AI šablona?

## Zdroje

- Anthropic: Improving frontend design through skills — https://claude.com/blog/improving-frontend-design-through-skills
- Vercel Web Interface Guidelines — https://vercel.com/design/guidelines
- Bold minimalism — https://www.creativebloq.com/design/graphic-design/what-is-bold-minimalism-the-bold-new-trend-sweeping-the-design-world
- Precision / geometric minimalism 2026 — https://studio2am.co/blogs/news/the-precision-turn-why-minimalist-geometric-design-is-reasserting-itself-in-2026
- Information density — https://hilton.org.uk/blog/information-density
- TV design: Android TV — https://developer.android.com/design/ui/tv/guides/foundations/design-for-tv ; Fire TV — https://developer.amazon.com/docs/fire-tv/design-and-user-experience-guidelines.html ; Smashing Magazine 2025 — https://smashingmagazine.com/2025/09/designing-tv-principles-patterns-practical-guidance/
- Screenshot-iterate workflow — https://medium.com/@rotbart/giving-claude-code-eyes-round-trip-screenshot-testing-ce52f7dcc563
