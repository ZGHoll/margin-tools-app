# Privacy

The app talks only to margintools.app and Margin's upload service. There are no ads, no analytics and no account.

## What it sends

When the game saves the addon's file, and only while **Send my file when the game saves it** is on, the app sends the parts
of that file Margin uses:

- item scans (vendor prices, item levels and the like) and recipe skill levels
- where you gathered herbs and ore, and the legs between them
- the beasts you skinned: where, which kind, its level and what it gave
- dungeon runs: time, loot, group size, level, class and the auction house they were priced at
- disenchant results
- your auction sales: item, quantity, price, time and whose auction house it was (US or Europe, Alliance, Horde or Blackwater)
- a few auction ids you saw, with your server and faction, so Margin knows which market they were at
- the addon's error notes, and counts of which addon features you used

"Share with Margin" and the other switches in the addon's Settings leave parts of this out.

**Names:** only if you turn on "Show me on the leaderboards" in the addon, the name you typed there is sent, and your full
clears with a party of five carry the five character names and classes. It's off unless you turn it on.

**Your own browser:** only if you turn on **Keep margintools.app up to date**, the app also keeps your professions, level,
class and auction house on Margin's server, under a random number and without a name, and opens margintools.app with that
number so your browser can show them. A browser can only read them. Turning it off deletes them; so do 90 days without
playing (`connect.go`).

**Your auction house gold:** only if you also turn on **Add my auction house gold to it**, the same place gets what the auction house
earned and cost you each day, for all characters on that account together, and the three items that sold best and cost most today, in 7
days, in 30 days and in all, so your browser can show Your ledger. No names, and nothing else about your gold. Anyone you give the copied
link to can see it. Turning it off deletes it (`connect.go`).

**Never sent:** the cooldowns it copies between your WoW accounts (they go into the addon's folder on this PC only), the big drops the app lists under Looted, your gold ledger (except as above), mail, settings or anything else on your PC. These parts are cut out on your PC, before
anything is sent (`trim.go`).

## What it downloads

The price file, the address of the upload service, and the number of the newest app version. If you click Update, the new version
from this project's GitHub releases. Like any website, the server
sees your internet address when the app connects. The upload service uses it only to limit how often one address can
upload, and doesn't store it.

## Turning it off

Each switch in the app's window works at once: prices, uploads, margintools.app and Start with Windows. Pause, in the menu of the icon by
the clock, stops everything. How uploads are used is described on [margintools.app/upload](https://margintools.app/upload.html).
