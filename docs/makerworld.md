# Skift et MakerWorld-projekt til Centauri Carbon

Kræver, at [profilerne](profiles.md) er importeret. Testet i Bambu Studio 02.09.02.62 på macOS med tre projekter lavet til P1S og X1C. Der blev kun slicet, ikke printet.

## Sådan gør du

1. Hent projektet fra MakerWorld som 3MF, og åbn det i Bambu Studio.
2. Klik på printeren øverst til venstre, og vælg **Elegoo Centauri Carbon 0.4 nozzle** (eller din dyse) under "User presets".
   Spørger Bambu Studio, hvad der skal ske med ændrede værdier, så vælg at overføre dem.
3. **Se hvert filament efter.** Bambu Studio vælger selv nye, og det kan være forkert uden at sige det. Se tabellen herunder.
4. Se procesprofilen efter, for eksempel "0.12mm Fine @Elegoo CC". Var projektet lavet med en særlig profil som "High Quality" eller "Strength", så vælg selv den, der ligner mest.
5. Er projektet lavet til en større printer, så se efter, at alt ligger inden for pladen (256 × 256 mm).
6. Slice, og se lagene igennem i **Preview**, før du printer.

Gem projektet under et nyt navn, så du stadig har originalen.

## Filamenter

| I projektet | Bambu Studio valgte | Gør dette |
|---|---|---|
| Bambu PLA Basic | Elegoo PLA | Passer. Skift, hvis du bruger PLA+ eller en anden slags |
| Bambu PLA Matte | Elegoo PLA | Vælg **Elegoo PLA Matte**, hvis du bruger mat PLA |
| Bambu PETG HF | Elegoo PETG | Passer. Vælg Elegoo Rapid PETG, hvis det er den, du har |
| Bambu TPU 95A | Elegoo Rapid TPU 95A | Vælg Elegoo TPU 95A, hvis det ikke er Rapid |
| **Bambu TPU for AMS** | **Elegoo PLA – forkert** | Vælg selv et TPU-filament |

Farverne følger med. Hvilken CANVAS-plads hver farve skal bruge, vælger du på siden **Device**, når du har trykket Print.

## Hvad følger med?

| Følger med | Følger ikke med |
|---|---|
| Laghøjden, ved at den nærmeste Elegoo-profil vælges | Resten af den oprindelige standardprofil. Elegoos værdier bruges i stedet |
| Alle procesindstillinger, som designeren selv har ændret | Designerens ændringer i filamentet, for eksempel blæserhastighed |
| Indstillinger på enkelte objekter | Bambus temperaturer. Elegoo-filamentets bruges i stedet |
| Plader, objekter, farver og støtte | |

Et eksempel på forskellen: Bambus "0.12mm Fine" har 2 vægge og 5 bundlag, Elegoos har 3 vægge og 3 bundlag. Er styrken eller bunden vigtig, så se tallene efter under **Strength**.

## Hvad blev testet?

| Projekt | Resultat |
|---|---|
| Én farve, PETG, P1S, standardprofil | Skiftede uden spørgsmål til "0.20mm Standard" og Elegoo PETG. Slicet: 11 t 7 min |
| Én farve, 7 plader, X1C, 17 ændrede procesindstillinger | Alle 17 fulgte med. Designerens blæserindstilling i filamentet gik tabt. Alle 7 plader kunne slices |
| 6 filamenter, 4 plader, P1S, 13 ændrede procesindstillinger, støtte | Alle 13 fulgte med. "TPU for AMS" blev til PLA. Alle 4 plader kunne slices, tre af dem med 2–3 filamenter |

Bambu Studio spurgte ikke om noget under testen, fordi automatisk overførsel af ændrede værdier var slået til i programmets indstillinger.
