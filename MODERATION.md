# MODERATION.md — pravidla a proces moderace

> **Komunita rozhoduje o popularitě. Pravidla rozhodují o přípustnosti. Popularita nerozhoduje o pravdě.**

Pravidla jsou v kódu na jednom místě (`internal/mod/rules.go`) a zobrazují se na `/pravidla`. Texty pravidel jsou **pracovní návrh vyžadující právní kontrolu**.

## Pravidla

| ID | Název | Kategorie hlášení | Závažnost (priorita) |
|---|---|---|---|
| P1 | Spam a manipulace | spam | 20 |
| P2 | Podvody | fraud | 60 |
| P3 | Výhrůžky | threat | 90 ⚠ |
| P4 | Podněcování k násilí | violence | 100 ⚠ |
| P5 | Soukromé údaje | privacy | 80 ⚠ |
| P6 | Autorská práva | copyright | 40 |
| P7 | Jiný nezákonný obsah | illegal | 50 |

⚠ = závažné: e-mailové upozornění moderátorům a posouzení na základě jediného hlášení.

**Není důvodem k odstranění:** politický názor, nesouhlas, kritika, satira, ostrý tón, nepopularita, záporné skóre, počet hlášení.

## Proces (pipeline)

```
uživatel → hlášení → případ (seskupení, deduplikace) → priorita
        → [volitelně AI: návrh kategorie, jen zvýší prioritu]
        → fronta pro člověka → rozhodnutí s pravidlem a odůvodněním
        → veřejné odůvodnění u obsahu + stránka případu
        → žádost o přezkum (autor / oznamovatel, 6 měsíců) → jiný moderátor s rolí admin
```

1. **Hlášení** (`/nahlasit`): kategorie, odůvodnění (u P7 povinné), nepovinný kontakt, potvrzení dobré víry (DSA čl. 16).
2. **Případ**: všechna hlášení na stejný obsah jdou do jednoho aktivního případu. Stejný prohlížeč nahlásí jeden obsah jen jednou.
3. **Priorita** (`mod.Priority`):
   ```
   priorita = závažnost + bonus + AI bonus
   bonus    = min(30, floor(10 · log2(1 + W)))     W = součet vah oznamovatelů
            = min(10, …) při podezření na koordinaci
            = 0 pokud byl stejný obsah již posouzen a ponechán
   váha     = 1 (identita ≥ 24 h), 0,5 (≥ 1 h), 0,25 (nová)
   AI bonus = +10 jen pokud AI navrhne „high“ s jistotou ≥ 0,7
   ```
   Jediné závažné hlášení (≥ 80) tedy vždy předběhne libovolný počet hlášení spamu.
4. **Koordinace**: ≥ 10 hlášení na jeden obsah během 10 minut → příznak „možná koordinace“ v administraci a strop bonusu. Nic se tím neodstraňuje ani nezamítá; moderátor je jen upozorněn, ať rozhoduje podle obsahu.
5. **AI** (volitelné, viz níže) — pouze návrh.
6. **Rozhodnutí** dělá vždy člověk: „ponechat“ nebo „odstranit“ + pravidlo + veřejné odůvodnění. Zapisuje se do auditního logu.
7. **Odůvodnění** (DSA čl. 17): u odstraněného obsahu se místo textu zobrazí pravidlo a důvod; na `/pripad/{id}` je rozhodnutí, datum a informace, že rozhodl člověk.
8. **Přezkum** (DSA čl. 20): autor i oznamovatel mohou jednou do 6 měsíců. Rozhoduje role `admin`, která nesmí být totožná s původním rozhodovatelem (vynuceno v DB vrstvě).
9. **Transparentnost**: souhrnná čísla na `/transparentnost`.

Žádný automatický proces (počet hlášení, skóre, AI) nemůže obsah odstranit. Ověřují to testy `TestReportGroupingDedupeAndNoAutoRemoval` a `TestAICanOnlyRaisePriority`.

## Role

| Role | Může |
|---|---|
| `moderator` | vidět frontu, rozhodovat otevřené případy |
| `admin` | totéž + rozhodovat přezkumy (ne vlastních rozhodnutí) |

Účty se zakládají jen z příkazové řádky serveru (`hlas moderator add`), deaktivují `hlas moderator disable`.

## AI modul

- Vypnutý, dokud není nastaven `AI_ENDPOINT`. Platforma bez něj funguje plně.
- Libovolný OpenAI-kompatibilní endpoint; **doporučen lokální model** (Ollama/llama.cpp), aby nahlášený obsah neopouštěl server.
- Prompt je veřejný a verzovaný: `internal/mod/prompts/moderation-v1.md`. Změna promptu = nový soubor + nová konstanta `PromptVersion`; verze se ukládá ke každému hodnocení.
- Výstup: `category`, `confidence`, `reason`, `rule`, `priority` — striktně validovaný.
- Ochrana proti prompt injection: viz SECURITY.md. AI nemá nástroje ani oprávnění; nejhorší následek úspěšné injekce je chybný návrh, který vidí člověk.
- **Testy politické symetrie**: `internal/mod/testdata/symmetry.json` obsahuje šablony s `{X}` a 16 politických aktérů. Stejná šablona musí pro každého aktéra dostat stejnou kategorii a jistotu v rozmezí 0,2.
  - `TestPromptSymmetry` (vždy): prompt se liší jen jménem aktéra.
  - `TestSymmetryHarnessDetectsBias` (vždy): testovací nástroj odhalí zaujatý klasifikátor.
  - `TestSymmetryLiveModel` / `hlas ai-symmetry FILE` (jen s `AI_ENDPOINT`): test skutečného modelu. **V tomto repozitáři zatím nebyl spuštěn proti žádnému modelu** — před nasazením AI je nutné jej spustit a výsledek zveřejnit.

## E-mailová upozornění

Při novém závažném případu (≥ 80) se odešle jeden e-mail na `MODERATION_EMAIL`: číslo případu, kategorie a odkaz `BASE_URL/admin/case/{id}`. Bez obsahu. Max. 20 e-mailů/h. Konfigurace pouze přes proměnné prostředí (`SMTP_*`).
