# Features

uutiset is a news reader for the terminal. It shows headlines, pictures and summaries, and
opens the full story in your browser.

## Choosing what to read

- Three news sources: Helsingin Sanomat, Hacker News and Lobsters.
- Switch between them with one key. The app starts with the source you used last.
- Add up to six feeds of your own, such as blogs and other news sites. Each gets its own
  number key.
- Add and remove feeds on a settings screen inside the app.
- Works with both RSS and Atom feeds.
- Open any other feed once by giving its address when you start the app.
- Browse one section or topic at a time. Hacker News has no sections.

## Browsing headlines

- Helsingin Sanomat shows the newest stories first. Hacker News and Lobsters keep their own
  ranking.
- Every headline shows its time. Hacker News and Lobsters stories also show the site they
  link to.
- Helsingin Sanomat stories for subscribers only are marked before you open them.
- Stories you have opened are dimmed until you quit.
- Move with the arrow keys or with Vim-style keys.

## Previews

- See the picture and summary of the selected story next to the list, or below it in a
  narrow window.
- Pictures are drawn as a screen of light dots on black, like an old newspaper print.
- If the feed has no picture or summary, the app looks for them on the story's own page.
  Some sites offer none or block this.
- Pictures need a terminal that can show them, such as Ghostty, kitty or WezTerm. Elsewhere
  the app works with text only. Pictures do not show inside tmux.
- Turn pictures on or off yourself if automatic detection gets it wrong.

## Opening stories

- Open the full story in your browser with Enter.
- Open the discussion of a Hacker News or Lobsters story with one key.

## Staying up to date

- News refreshes by itself every five minutes. You can change how often, or refresh at any
  time.
- A refresh keeps your place: the same section and the same story, if it is still listed.

## Using it in scripts

- Print the headlines as plain text and exit.

## Privacy and safety

- No account.
- Story text and links cannot send hidden commands to your terminal.
- Previews of links to other sites cannot reach devices on your local network.

## Installing

- A ready-made download for Macs with Apple silicon or Intel, or one command with Go.
- Free and open source.
