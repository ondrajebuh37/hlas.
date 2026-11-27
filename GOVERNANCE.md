# GOVERNANCE.md

## Cíl

hlas. je veřejný prostor, ne produkt na prodej pozornosti. Správa projektu má zajistit, že zůstane **nestranný, transparentní, bezplatný a bez reklam**.

## Neměnné závazky

Tyto zásady nelze změnit běžným PR; změna vyžaduje veřejnou diskusi (issue s označením `governance`) trvající alespoň 30 dní a souhlas správců:

1. Žádné reklamy, sledovací ani analytické skripty, prodej dat.
2. Žádná personalizace řazení podle osoby čtenáře nebo jeho názorů.
3. Obsah neodstraňuje automat; rozhoduje člověk s veřejným odůvodněním.
4. Algoritmy řazení jsou veřejné a deterministické.
5. Otevřený zdrojový kód pod AGPL-3.0.

## Rozhodování

- **Kód**: PR s aspoň jedním schválením správce a zelenou CI.
- **Algoritmus a jeho parametry** (`internal/rank`, `ALGORITHM.md`): PR musí popsat důvod, dopad a ideálně data; ponechán otevřený min. 7 dní.
- **Pravidla moderace a prompt AI**: změna = veřejný PR, min. 14 dní na připomínky, oznámení na webu s datem účinnosti.
- **Politická nestrannost**: správci a moderátoři nesmí rozhodovat případy, v nichž mají střet zájmů (např. členství ve straně, jíž se obsah týká), a mají povinnost se zdržet.

## Provozovatel instance

Kód je otevřený; každou běžící instanci provozuje konkrétní subjekt, který je za ni právně odpovědný (identifikace na `/provozovatel`). Provozovatel musí zveřejnit:

- identifikaci a kontakt,
- zdroje financování a vlastnickou strukturu,
- souhrnné údaje o moderaci (`/transparentnost`) — DSA čl. 15 (pro malé a mikropodniky platí výjimky, viz čl. 19).

## Financování

Doporučené zdroje: dary, granty, veřejné podpory s transparentními podmínkami. Dárce nesmí získat vliv na obsah, řazení ani moderaci. Dary nad stanovenou hranici se zveřejňují.

> ⚠ **Rozhodnutí vyžadující provozovatele:** právní forma (spolek / ústav / s.r.o.), způsob financování, kdo je správcem osobních údajů. Tento repozitář je nerozhoduje.
