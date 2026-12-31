# Video (`video-stack/serve.py`, `llm.ol1n.com/v1/video/*`)

Přesunuto z `CLAUDE.md`.


Jeden job server na SPARKu pro dvě věci: krátký klip z obrázku („Rozhýbat“
v Image Studiu) a minutový příběh (StoryStudio). Render trvá minuty až
hodinu, server drží frontu a stav jobů v `jobs/<id>.json`, appka jen polluje
a stahuje mp4 (kontrola `mp4LooksComplete`). `VIDEO_URL` přepne server
(výchozí `https://llm.ol1n.com`, jen `StoryService`; `VideoService` má URL
pevnou). Kontrakt API je v README video-stacku.

## Rozhýbat (Image Studio)

Akce na dlaždici otevře `_AnimateSheet`: nahoře **vlastní pohyb** (text
+ délka 5/10/15 s), pod ním scény ze serveru (`scenes/*.json`). Vlastní
pohyb jde jako `POST /jobs {prompt, beats}` místo `{scene}`: server text
přes LLM gateway (alias `shop`, few-shot) přepíše do anglického promptu
pohybu ve tvaru, který Wan drží (oblouk s koncovou pózou, bez kamery),
a když LLM neběží nebo odpoví česky, pošle text tak, jak je — umT5 ve Wanu
je vícejazyčný. Nabídka se ukáže, jen když katalog `GET /scenes` vrátí
`custom` (meze: max beatů, délka promptu, s a min na beat) — starší server
ho nemá a appka pak ukáže jen scény. Stav `ImageStudioState.videoCustom` je
app-scoped jako `availableScenes`, přenáší se při každé přestavbě stavu.
Uzel: `isVideo`, `sceneId` null, `prompt` = text uživatele,
`videoBeats` = délka; retry pošle totéž znovu.

### Podle videa

Řádek „Podle videa" v `_AnimateSheet` (jen když katalog vrátí `drive`,
stav `ImageStudioState.videoDrive`, app-scoped jako `videoCustom`). Klip
z Fotek (`image_picker.pickVideo`) nebo Souborů (`file_picker`); nad
`maxUploadMb` appka odmítne hned. `DriveTrimScreen` přehrává ve smyčce jen
vybraný úsek, posuvníky začátku a délky v mezích serveru, přepínač „Zvuk
z videa" a odhad minut.

`animateDrive()` zkopíruje klip vedle PNG jako `<sha256>.<ext>` (jedna kopie
na obsah) a založí uzel `isVideo` s `driveId`, `driveFileName`,
`driveStart`, `driveSeconds`, `driveAudio`. `VideoService.animateDrive`:
`HEAD /drives/<sha>`, při 404 streamovaný `PUT` (průběh `GenUploading` →
„Nahrávám video N %"), pak `POST /jobs {drive, start, seconds, audio}`;
když server klip mezitím smazal (404 na POST), nahraje ho jednou znovu.
Fáze `pose` chodí jako `GenRunning(0, 0)` → „Čtu pohyb z videa…".
Chybný drive job si jobId nenechá: retry pošle úsek znovu z lokální kopie.
Smazání sezení maže kopii klipu, jen když ji nepoužívá jiné sezení.
Server: video-stack README, „Podle videa"; plán `docs/plan-pohyb-podle-videa.md`.

## StoryStudio

Ikona klapky v Chatu. Katalog příběhů `GET /stories` (scénář, role s českým
popisem vzhledu, odhad minut), uživatel obsadí role vlastními obrázky
(Fotky/Soubory, 1536 px) — co nepošle, doplní server z výchozích postav
(`default` u role). Jeden projekt = jeden job:

- **Review** (výchozí zapnuto): job se po nakreslení 12 keyframů zastaví ve
  stavu `review`. Appka ukáže mřížku keyframů (JPEG přes
  `…/keyframes/NN`, cache v provideru podle `keyframesVersion`), klepnutí
  označí záběr k překreslení (nový seed), tužka upraví jeho anglický popis.
  `POST /approve {}` = animovat, `{redo, keyframe}` = překreslit a znovu
  review. Bez review jede job rovnou do konce.
- **Průběh** `phase`: keyframes → compile → render (beat/beats) → assemble
  → rife → voice → music → mix; `storyProgressFraction` váží render nejvíc.
- **Výsledek**: hlavní mp4 s vypravěčem a hudbou se stáhne hned, varianty
  `sub` (vypálené titulky) a `16x9` až na klepnutí.
- **Chyba**: `serverFailed` rozhoduje o „Zkusit znovu“ — selhal-li job na
  serveru (nebo se neodeslal), jde nový job se stejným obsazením; selhalo-li
  stažení nebo síť, appka se jen znovu napojí.
- **Persistence**: Hive box `story_projects`, klíč `all`; obrázky postav
  a videa v `applicationSupport/story_studio/` (relativní jména,
  `StoryFiles.baseDir`). Resume při startu, návratu do popředí a 5 s po
  výpadku sítě, i pro projekty v review (jeden poll ověří, že pořád čekají).
- Smazání projektu v telefonu job na serveru nezastaví — server cancel nemá.

## Beat přehrávač

Ikona vlny v Chatu. Přehrává stroboskopy z labu ne jako MP4, ale jako
snímky na beat, který slyší mikrofon — hudba hraje z okolí (repro, klub).

```
lab video pack recept.yaml ─▶ <jméno>.beatpack ─AirDrop─▶ Soubory ─▶ import
                              (JPEG + doby na snímek)

mikrofon ─▶ BeatTracker ─▶ hodiny beatu ─▶ BeatSchedule ─▶ snímek
            kopák 35–100 Hz, tempo        (doby na snímek,
            autokorelací, fáze             díl nebo vše, smyčka)
            hřebenem, PLL
```

- **Balíček**: `lab video pack` (viz `tools/lab/README.md`). Import přes
  `file_picker` (libovolný soubor, kontroluje se `manifest.json` a všechny
  snímky), rozbalí se do `Documents/beatpacks/<čas>-<jméno>/`; složka je
  záznam, Hive se nepoužívá.
- **BeatTracker** (`lib/services/beat_tracker.dart`, čistý Dart, testy na
  syntetickém technu): obálka v pásmu kopáku, nástupy, tempo autokorelací
  v okně 6 s s preferencí BPM balíčku (proti polovičnímu/dvojitému tempu),
  fáze hřebenem přes nástupy, PLL. Bez kopáku v poslední 1,5 s
  (breakdown, řeč) se nesynchronizuje a běží dál v posledním tempu.
  Nové tempo se převezme po třech shodných odhadech.
- **Ťuknutí** na obrazovku: se slyšeným kopákem posune fázi (když kopák
  sedí mimo dobu, na které záleží; posun se pamatuje, ↺ ho zapomene), bez
  mikrofonu nastaví tempo i fázi (tap tempo).
- **Čas**: mikrofon chodí po blocích, takže audio čas se vůči hodinám
  převádí podle nejméně zpožděného bloku. Snímek nikdy necouvne; díl
  začíná na další době. Displej nezhasne (`wakelock_plus`), systémové
  lišty jsou skryté.
- Dlouhý stisk ukáže ovládání: BPM, stav mikrofonu, úroveň kopáku, výběr
  dílu (nebo všechny za sebou).

