# ALGORITHM.md — řazení a adaptivní skrývání skóre

Tento dokument popisuje **všechny** mechanismy, které na hlas. ovlivňují pořadí nebo viditelnost obsahu. Implementace: `internal/rank/rank.go` (čisté funkce), `internal/store/votes.go` a `internal/store/posts.go` (použití). Testy: `internal/rank/rank_test.go`, `internal/store/store_test.go`, `internal/web/web_test.go`.

Platí tři principy:

1. **Stejně pro všechny.** Žádný vzorec nezná čtenáře, autora, jeho historii, politickou orientaci ani obsah textu. Feed je pro všechny čtenáře stejný (liší se jen zvýraznění vlastního hlasu).
2. **Popularita není pravda.** Skóre řadí, ale nic neodstraňuje. Příspěvek se záporným skóre zůstává ve feedu „Nejnovější“ a na přímém odkazu.
3. **Deterministicky a testovatelně.** Stejná data → stejný výsledek. Žádná náhoda, žádné strojové učení.

Parametry označené **EXPERIMENTÁLNÍ** jsou rozumné výchozí hodnoty, ne hodnoty změřené na provozu hlas. Měly by být po spuštění vyhodnoceny a jejich změna musí projít veřejným PR (viz GOVERNANCE.md).

---

## 1. Skóre

```
score = upvotes − downvotes
```

- Jeden hlas na **prohlížeč** a příspěvek (primární klíč `(post_id, voter_key)`). Není to jeden hlas na **osobu** — viz PRIVACY.md, oddíl Kompromis.
- Hlas lze změnit (▲ → ▼) nebo odebrat (opětovné stisknutí stejného tlačítka).
- „Platné hlasy“ = aktuálně existující hlasy (`up + down`). Odebraný hlas přestává být platný.

## 2. Řazení

| Pohled | Vzorec | Obsahuje |
|---|---|---|
| **Nejnovější** (výchozí) | `ORDER BY created_at DESC, id DESC` | všechny viditelné příspěvky |
| **Relevantní** | `ORDER BY hot DESC, id DESC` | všechny viditelné příspěvky |
| **Nejlepší dnes / týden / měsíc** | `ORDER BY score DESC, id DESC` v okně 24 h / 7 d / 30 d | jen příspěvky se **zveřejněným** skóre |

### 2.1 Relevantní (hot)

```
s_eff = score, pokud je skóre zveřejněné, jinak 0
hot   = sign(s_eff) · log10(max(|s_eff|, 1)) + (created_at − EPOCH) / 45 000
EPOCH = 2026-01-01T00:00:00Z
```

- Logaritmus: prvních 10 hlasů má stejnou váhu jako dalších 90. Zabraňuje tomu, aby jeden virální příspěvek držel čelo dny.
- 45 000 s = 12,5 h: skóre +10 vyrovná 12,5 hodiny stáří. **EXPERIMENTÁLNÍ.**
- Hodnota `hot` nezávisí na aktuálním čase, proto se ukládá do sloupce a přepočítává jen při hlasování a při zveřejnění skóre. Řazení je čisté indexové čtení.

**Ochrana nových příspěvků před „zánikem“.** Dokud je skóre skryté, `s_eff = 0`. Nový příspěvek proto soutěží jen svou novostí: předběhne den starý příspěvek, pokud má ten skóre nižší než zhruba +83 (log10(83) ≈ 86 400 / 45 000 ≈ 1,92). Test `TestHotHiddenNewPostNotBuried` ověřuje případ s +20. Navíc je každý příspěvek vždy ve feedu „Nejnovější“, který je výchozí.

### 2.2 Nejlepší dnes / týden / měsíc

Jen příspěvky se zveřejněným skóre. Kdyby žebříček obsahoval i příspěvky se skrytým skóre, jejich **pozice** by prozradila skryté skóre. Seznamy ID se kešují 30 s (`TopCacheTTL`), stav příspěvku (odstranění) se ale načítá vždy aktuálně.

### 2.3 Vyhledávání

Řazeno výhradně chronologicky (ne podle skóre ani podle „relevance“), aby nešlo skryté skóre odhalovat dotazy.

### 2.4 Trendy (hashtagy nahoře)

```
trendy(země) = 12 hashtagů s nejvíce viditelnými příspěvky za posledních 7 dní,
               pořadí: počet příspěvků DESC, pak abecedně
```

- Hashtag = `#` na začátku slova + 2–30 písmen/číslic/`_`; max. 5 na příspěvek. Normalizace: malá písmena, bez diakritiky (`#ANO` = `#ano`, `#Škoda` = `#skoda`), zobrazuje se první použitý zápis.
- **Žádný redakční zásah, žádná personalizace, žádné váhy podle strany či obsahu.** Každý příspěvek přispívá jedničkou; skóre ani počet hlasů trendy neovlivňují (skryté skóre tak nemůže uniknout ani tudy).
- Přepočet nejvýše jednou za minutu na zemi (`TrendTTL`); čtení je O(1).
- **Omezení:** kdo napíše hodně příspěvků s jedním hashtagem, posune ho nahoru. Brzdí to limity publikování (3 příspěvky / 10 min na prohlížeč, 30 / 10 min na IP) a zákaz duplicitního textu (24 h). Počty nezobrazujeme, aby trendy nesváděly k soutěžení. **EXPERIMENTÁLNÍ** okno 7 dní a limit 12.

### 2.5 Země a značky

Každá země je samostatný prostor (`posts.country`): vlastní feed, trendy i hranice zobrazení skóre se počítá z dat celé platformy. Značka se mění jen slovem: `hlas.` (CZ, SK), `głos.` (PL), `wahl.` (DE, AT), `vote.` (GB, US). Spuštěné země určuje `HLAS_COUNTRIES` (výchozí `CZ`).

Výběr země pro požadavek (nic se neukládá kromě explicitní volby):

1. vlastní volba (cookie `z`, nastaví se jen tlačítkem na `/zeme`),
2. země z hlavičky důvěryhodné proxy (např. `CF-IPCountry` od Cloudflare) — **jen pokud je země spuštěná**,
3. jazyk prohlížeče (`Accept-Language`) — jen spuštěné země,
4. výchozí země.

Vlajka uprostřed hlavičky ukazuje vybranou zemi; stránka `/zeme` říká, *podle čeho* byla vybrána (poloha / jazyk / volba).

### 2.6 Stránkování a cache

- „Nejnovější“ a „Relevantní“ používají **keyset stránkování** (`?po=…` = poslední `(čas, id)` resp. `(hot, id)`): každá stránka je jedno vyhledání v indexu, nezávisle na hloubce. Kurzor „Relevantní“ obsahuje `hot`, které počítá se skrytým skóre jako s 0 — nic neprozradí.
- „Nejlepší“ žebříčky mají klasické stránky (max. 50).
- Feed je pro všechny čtenáře stejný, proto se výsledek drží 2 s v paměti (`FeedCacheTTL`); nový, smazaný nebo moderovaný příspěvek cache okamžitě zneplatní. Hlas ji nezneplatní: skóre na stránce může být až 2 s staré, vlastní hlas čtenáře se čte vždy čerstvě. Čtenářům bez cookie se posílá rovnou hotová zkomprimovaná stránka.

---

## 3. Adaptivní skrývání skóre

### 3.1 Proč

Vidět cizí hlasy ovlivňuje, jak hlasujeme:

- **Muchnik, Aral & Taylor (2013)**, *Social Influence Bias: A Randomized Experiment*, Science 341(6146): náhodně přidělený první kladný hlas zvýšil pravděpodobnost dalšího kladného hlasu o 32 % a výsledné hodnocení o 25 %. Negativní manipulace byla komunitou korigována — asymetrický efekt stáda.
- **Salganik, Dodds & Watts (2006)**, *Experimental Study of Inequality and Unpredictability in an Artificial Cultural Market*, Science 311(5762): zobrazení popularity zvýšilo nerovnost i nepředvídatelnost úspěchu.
- **Lorenz et al. (2011)**, *How social influence can undermine the wisdom of crowd effect*, PNAS 108(22): informace o odhadech druhých snižuje rozmanitost a přesnost kolektivního úsudku.

Odtud plyne návrh: první hlasy mají vznikat **nezávisle**. Až když je hlasů dost, aby jeden či dva nezávislé hlasy výsledek neurčovaly, skóre zveřejníme. Podobný přístup (dočasné skrytí skóre komentářů) používají i jiné diskusní platformy.

Literatura neurčuje konkrétní číselnou hranici. **Všechny číselné parametry níže jsou EXPERIMENTÁLNÍ.**

### 3.2 Pravidla

1. Nový příspěvek má skóre skryté.
2. Rozhoduje **počet platných hlasů** `n = up + down`, ne čisté skóre (jinak by kontroverzní příspěvek 50:50 zůstal skrytý navždy).
3. Skóre se zveřejní v okamžiku, kdy `n ≥ T` (hranice platná v daný den).
4. **Monotónnost:** jednou zveřejněné skóre se znovu neskrývá (ani když hlasy odeberou, ani když hranice vzroste).
5. Pravidla jsou stejná pro všechny příspěvky. Pokud hranice klesne, při denním přepočtu se zveřejní **všechny** skryté příspěvky, které novou hranici splňují.

### 3.3 Výpočet hranice T

Aktivita `m` = průměrný počet platných hlasů na příspěvek u příspěvků vytvořených v okně, s vynecháním posledních 24 h (ty ještě hlasy sbírají), bez testovacích a odstraněných příspěvků.

```
věk platformy A = dny od prvního ne-testovacího příspěvku

A < 7:          T* = 5
7 ≤ A < 30:     m = m7
A ≥ 30:         m = (m7 + m30) / 2

T* = clamp( ceil(α · m), T_min, T_max )          α = 0,20   T_min = 5   T_max = 50
T  = clamp( T*, T_prev − Δ, T_prev + Δ )         Δ = max(1, ceil(0,20 · T_prev))
```

Vlastnosti:

- **Monotónní** v `m` (víc aktivity → vyšší nebo stejná hranice) — `TestThresholdMonotoneAndBounded`.
- **Omezená** na ⟨5, 50⟩.
- **Tlumená**: denně se mění nejvýše o 20 % (min. 1). Útočník, který krátkodobě nafoukne aktivitu, posune hranici jen pomalu — `TestNextThresholdStepLimit`.
- Přepočítává se **nejvýše jednou denně** (UTC), líně při prvním použití daný den nebo plánovaným úkolem každých 10 minut. Historie je v tabulce `thresholds` a veřejně na `/algoritmus`.

Interpretace α = 0,2: skóre se zveřejní, když příspěvek získá zhruba pětinu hlasů typického příspěvku. Při malé aktivitě drží hranici dole T_min = 5 (pod 5 hlasů by jediný hlas měnil skóre o desítky procent).

### 3.4 Příklady

| Situace | m7 | m30 | Výpočet | T |
|---|---|---|---|---|
| 3. den provozu | – | – | první týden | 5 |
| 10. den, průměr 12 hlasů | 12 | – | ceil(2,4)=3 → min 5 | 5 |
| 20. den, průměr 40, včera T=5 | 40 | – | T*=8, krok max 1 | 6 |
| 60. den, m7=100, m30=60, včera T=16 | 100 | 60 | T*=16 | 16 |
| velká aktivita, m=1000, včera T=50 | 1000 | 1000 | T*=50 (strop) | 50 |

### 3.5 Únik skrytého skóre — ošetřené cesty

| Cesta | Ochrana | Test |
|---|---|---|
| HTML | Šablony dostávají `PostView`, skóre se plní jen přes `Post.PublicScore()`, které při skrytí vrací `ok=false`. Pole `score` je v `store.Post` neexportované. | `TestHiddenScoreNeverLeaks`, `TestScoreHiddenUntilThresholdAndNeverRehidden` |
| JSON odpověď hlasování | klíče `score/up/down` chybí, dokud není zveřejněno | `TestHiddenScoreNeverLeaks` |
| Pořadí ve feedu „Relevantní“ | `s_eff = 0` | `TestHiddenScoreDoesNotAffectOrdering` |
| Pořadí v žebříčcích | skryté příspěvky vyloučeny | tamtéž |
| Vyhledávání | řazení jen podle času | — |
| Cache | HTML `Cache-Control: private, no-cache`, JSON `no-store`; service worker HTML nekešuje | `TestHiddenScoreNeverLeaks` |
| Klientský JS | JS nedostává nic, co nemá i HTML | — |
| Počet hlasů | nezobrazuje se ani „chybí X hlasů“ (prozradilo by to `n`) | — |

**Zbytkové riziko:** okamžik zveřejnění prozrazuje, že `n` právě dosáhlo `T`. Kdo by pozoroval jeden příspěvek a sám hlasoval, může odhadnout `n`, ne však znaménko skóre před zveřejněním.

### 3.6 Omezení

- Hranice je platformová, ne tematická ani národní: hashtagy či země s menší aktivitou budou mít skóre skryté déle.
- Příspěvky, které nikdy nedosáhnou `T`, mají skóre skryté trvale. To je záměr — malý vzorek hlasů nemá vypovídací hodnotu.
- Ochrana proti opakovanému hlasování je slabší než u systémů s účty (viz PRIVACY.md).

## 4. Testovací scénáře

| Scénář | Test |
|---|---|
| novější příspěvek se stejným skóre je výš | `TestHotRecencyAndScore` |
| skóre 10 = 12,5 h novosti | `TestHotRecencyAndScore` |
| nový skrytý příspěvek není pohřben | `TestHotHiddenNewPostNotBuried` |
| fáze hranice (týden, měsíc), strop, záporná data | `TestRawThresholdPhases` |
| monotónnost a meze | `TestThresholdMonotoneAndBounded` |
| denní krok a konvergence | `TestNextThresholdStepLimit`, `TestAdaptiveThreshold` |
| přepočet max. 1× denně | `TestAdaptiveThreshold` |
| pokles hranice zveřejní všechny splňující příspěvky | `TestThresholdDropRevealsEqually` |
| zveřejnění při 5 hlasech včetně záporných, žádné opětovné skrytí | `TestScoreHiddenUntilThresholdAndNeverRehidden` |
| změna / odebrání / duplicitní hlas | `TestVoteChangeRemoveDuplicate`, `TestVoteToggleAndChange` |
| záporné skóre nic neodstraní | `TestSorting` |
| žebříčky bez skrytých příspěvků, okna den/týden | `TestSorting`, `TestHiddenScoreDoesNotAffectOrdering` |
| trendy: pořadí, normalizace, okno, oddělení zemí | `TestTagsAndTrending`, `TestHashtagsAndTrendingBar` |
| keyset stránkování bez duplicit, nepřátelské kurzory | `TestKeysetPagination`, `TestKeysetPagerLinks` |
| cache feedu a stránek | `TestFeedCache`, `TestAnonymousPageCache` |
| výběr země | `TestResolve`, `TestCountries` |
