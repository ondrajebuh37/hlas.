# Architektonická rozhodnutí

Krátké záznamy rozhodnutí (ADR). Každé uvádí důvod a cenu.

### ADR-1: Monolit v Go se server-side renderingem
**Proč:** jedna statická binárka (~13 MB), žádný build frontendu, funguje bez JS, minimální provoz. Go má v standardní knihovně HTTP server, šablony s kontextovým escapováním, kryptografii (včetně PBKDF2 od 1.24).
**Cena:** méně „aplikačního“ pocitu než SPA; vyřešeno minimálním JS pro hlasování bez reloadu.

### ADR-2: SQLite (modernc.org, čisté Go) ve WAL režimu
**Proč:** jeden soubor, online zálohy, bez dalšího serveru; čisté Go umožní křížovou kompilaci pro ARM bez cgo. Změřená kapacita (ALGORITHM/DEPLOY) mnohonásobně převyšuje cílovou zátěž.
**Cena:** jediná zapisující instance; horizontální škálování by vyžadovalo PostgreSQL (připraveno izolací SQL v `internal/store`). Jediná externí závislost projektu.

### ADR-3: Žádné účty, pseudonymní identita prohlížeče
**Proč:** minimum osobních údajů, žádné e-maily, žádná hesla k úniku. Klíče odvozené per objekt brání propojení hlasů z databáze.
**Cena:** jeden hlas na prohlížeč, ne na osobu (PRIVACY.md). Smazat vlastní příspěvek lze jen z původního prohlížeče.

### ADR-4: Skóre jen přes `PublicScore()`
**Proč:** únik skrytého skóre je chyba, která se snadno zavleče novou šablonou. Neexportované pole v `store.Post` ji činí kompilátorem nemožnou mimo balík `store`.

### ADR-5: Hot hodnota uložená ve sloupci
**Proč:** vzorec nezávisí na aktuálním čase, takže ho lze uložit a řadit indexem. Přepočet jen při hlasu/zveřejnění.

### ADR-6: AI jen poradně, za rozhraním, volitelně
**Proč:** AI nesmí být arbitr zákonnosti; výstup je data se schématem; nefunkční AI nesmí blokovat moderaci.

### ADR-7: Rate limiting v paměti
**Proč:** IP adresy se nesmí dostat na disk. **Cena:** limity se resetují při restartu a nefungují přes více instancí.

### ADR-8: Licence AGPL-3.0
**Proč:** kdokoli smí kód používat a upravovat, ale **kdo provozuje upravenou verzi jako veřejnou službu, musí zveřejnit její zdrojový kód** (§13). Tím je zaručeno, že žádný provozovatel nemůže tajně změnit algoritmy řazení nebo moderace a dál tvrdit, že jde o „hlas.“.
**Důsledky:** firmy, které nechtějí zveřejňovat úpravy, kód nepoužijí; pro veřejný prostor je to žádoucí. Odkaz na zdrojový kód je v patičce (`HLAS_SOURCE_URL`) — **provozovatel upravené verze jej musí nasměrovat na svůj kód**.
**Alternativy:** MIT/Apache-2.0 (umožní uzavřené forky — nevhodné pro transparentnost), GPL-3.0 (nevztahuje se na provoz přes síť), EUPL-1.2 (kompatibilní, evropská; zvažitelná alternativa). ⚠ **Konečnou volbu licence potvrzuje vlastník projektu.**
