# The screens around the page: Gomium next to Chromium 162

Compared on 2026-12-24 on Windows, dark, 1280 by 900. "Seen" compares pictures: Chromium
162.0.8227.0 with an empty profile and no window, and Gomium drawn off screen. "Source" compares
Chromium's source with Gomium's code, for what shows only in a window. No real window of Gomium
was looked at. A row that is done says so. What the right-click menus and the settings pages lack
in detail is in [SettingsMap.md](SettingsMap.md) and counts here as one row for each screen.

| # | Screen | Chromium 162 | Gomium | How |
|---|---|---|---|---|
| 1 | Error page | "This site can't be reached", the reason, advice, ERR_ code, Reload and Details, in the page's font | the same; left out are running the network diagnostics of Windows or macOS, and the game while offline | done |
| 2 | Error page | the title of the tab is the site's name | the same | done |
| 3 | Find | a small bubble at the top right over the page | the same; left out: it doesn't slide in, and its buttons have no tooltips | done |
| 4 | Find | number of hits, line, arrows and cross in Chromium's look and icons | the same, and black on yellow and orange in the page | done |
| 5 | History | side menu, search field, days as headings, one card for each day | the same; left out are "Tabs from other devices" (no sync), "Sort by groups" and the picture beside the title. An address has one row, at its last visit, where Chromium has one for each day | done |
| 6 | History | site icons, a box to tick and a menu for each row, delete the ticked | the same, also "More from this site" and the star that deletes a bookmark. The colours in light are from Chromium's source, not measured | done |
| 7 | History | title "History" | the same | done |
| 8 | Bookmarks | folders at the left, search field, list, menu | the same; left out are what Gomium lacks (tab groups, split view), "Help center" and the picture beside the title | done |
| 9 | Bookmarks | folders, order by hand (dragging, cut and paste), edit, export and Undo; no import | source |
| 10 | Dialogs | `alert` shows a dialog and waits | the same | done |
| 11 | Dialogs | `confirm` asks | the same; OK is refused while a program uses the mouse or the keyboard | done |
| 12 | Dialogs | `prompt` asks | the same | done |
| 13 | App menu | a search field for commands, bookmarks and closed tabs, two big buttons, cards of rows, "Exit" and "Settings" below | the same, compared in real windows on 2026-12-25; keyboard, mouse and found letters too | done |
| 14 | App menu | New Incognito window: dark window, "You've gone Incognito", the button with its card, bubbles for Ctrl+H and Ctrl+Shift+Del | the same; kept in memory until the last such window closes. The reading list isn't named, for Gomium has none | done |
| 15 | App menu | the profile and passwords and autofill | the page for passwords; the profile and its autofill are missing | partly |
| 16 | App menu | History, Bookmarks and lists open submenus | the same (including "Bookmark all tabs..."); no reading list, no import | done |
| 17 | App menu | tab groups | none | source |
| 18 | App menu | Extensions | none | source |
| 19 | App menu | Zoom in one row: minus, percent, plus, full screen | the same, full screen with F11 too; the row can not be reached with the arrow keys | done |
| 20 | App menu | Print | none | source |
| 21 | App menu | Search with Google Lens, Translate | none | source |
| 22 | App menu | Find and edit with cut, copy, paste | the same, for the page only | done |
| 23 | App menu | Cast, save and share | save the page, copy its address | source |
| 24 | App menu | Find, edit, and more tools | find, cut, copy, paste, tab search and developer tools; no task manager, no performance panel | partly |
| 25 | App menu | About, a page with the version and a link to the help | the same, without the line about the copyright | done |
| 26 | App menu | Exit | the same: closes all windows | done |
| 27 | Profile button | a card with the picture, the account and the profiles | a card with the picture, a button to sign in to Google and the passwords. Left out is what Gomium has not: more profiles, guests, an account of the browser | done |
| 28 | Developer tools | elements, sources, network, performance, storage and more, docked at the right | the same page (Chromium's own), docked at the right, left or bottom, or in a window of its own; Ctrl+Shift+J opens it at Console; Elements, Console and Network work, some other panels have no data yet | partly |
| 29 | Tabs | a card with title, site and picture when the mouse rests on a tab | the same without the picture (a Mac has none in Chromium either) and without the memory used | done |
| 30 | Tabs | a loudspeaker on a tab that plays, and mute | the same; "Mute site" in the menu of the tab is kept for the site | done |
| 31 | Tabs | pinned tabs | the same; they are not opened again at the next start | done |
| 32 | Tabs | groups with names and colours | none | source |
| 33 | Tabs | dragging a tab out into a window of its own | tabs reorder by dragging or Ctrl+Shift+PageUp/PageDown, "Move tab to new window" detaches a tab, and right-clicking the tab strip or a tab offers "Reopen closed tab" and "Bookmark all tabs..."; dragging a tab out into a window is missing | partly |
| 34 | Tab search | a tall panel at the left with a search field, open and recently closed tabs | the same, compared in real windows; the tabs of this window only, it does not slide in | done |
| 35 | Address bar | an icon for the site's settings, or "Not secure", "File"; a magnifying glass only while one types and on a new tab | the same, and a click on it says how the page came. Pictures over http: on an https: page don't change it yet | done |
| 36 | Address bar | "Chromium" and its icon before chrome:// pages | the same with "Gomium" | done |
| 37 | Address bar | the address completes itself while typing | only rows below | source |
| 38 | Address bar | suggestions from the search engine | built, off | source |
| 39 | Address bar | hints on buttons when the mouse rests on them | the same, also for what a page gives a title. Shapes in an SVG picture have that of the picture; form fields have no hint of their own | done |
| 40 | Star | a bubble with name and folder after a click | the same, compared in real windows; "Choose another folder..." opens a list of them, not Chromium's editor | done |
| 41 | Downloads | a button in the toolbar with progress and a bubble | the same button with the ring and the number, the same list with bar, time left, pause, resume and cancel; a file that failed starts over (Chromium goes on where it ended, if the server can); no list of files that another window saved; no question when the last window closes during a download | partly |
| 42 | Downloads page | pause, resume, cancel, retry | the same; "Retry" starts over | done |
| 43 | Toolbar | side panel, extensions, pinned buttons | none | source |
| 44 | Back and Forward | a list of pages when the button is held | the same: hold, pull down or right click; 12 pages, then the last one of each site before. Measured in Chromium, Gomium only drawn off screen | done |
| 45 | New tab page | "Customize Chromium" with colours and pictures in a side panel | "Customize Gomium" | seen |
| 46 | New tab page | the shortcuts can be dragged into another order | none | source |
| 47 | Bookmarks bar | folders; no dragging, no "All Bookmarks", no menu of its own | source |
| 48 | Settings | a search field, and 13 more pages | none; four pages | seen |
| 49 | Settings, privacy | Privacy Guide, Safety Check, cookies, security | none | seen |
| 50 | Site settings | about 40 permissions, a page for each and for each site, "Recent activity", "Add a site" | the same for the 9 that Gomium has, compared in real windows on 2026-12-25; no search on the pages, no patterns such as [*.]example.com | partly |
| 51 | Right-click menu of a page | entries for printing, casting, reading mode, translating, spelling and more | missing, listed in SettingsMap.md | source |
| 51a | Right-click menu of a link | "Open link in new window", and Shift with a click | the same | done |
| 51b | Right-click menu of a link | "Open link in Incognito window", with the window itself | the same | done |
| 51c | Right-click menu of a link | "Open link in split view", "Create QR code for this link" | none | source |
| 51d | Right-click menu of a picture | "Copy image", for a video "Copy video frame" | on Windows; GoDeep needs a clipboard for pictures first | source |
| 52 | Address of a link under the mouse | a line in the bottom left corner after 80 ms: a third of the window wide, all of the address after 1.6 s; it moves out of the way of the mouse | the same, but it moves to the right corner where Chromium's goes below the window | done |
| 53 | Printing | print preview | none | source |
| 54 | Zoom | a bubble with percent, smaller, larger and Reset, for 1.5 s after a key or Ctrl and the wheel, or by a click on the lens in the address bar | the same, on a Mac the wheel scrolls with Ctrl too | done |
| 55 | Shortcuts | 80 rows in `accelerator_table.cc`, some for the same thing | a part of them; the sign-in thread keeps the tables | source |
| 56 | Leaving a page | "Leave site?" | another thread's work | source |
| 57 | HTTP passwords | a dialog for name and password (Basic, Digest, NTLM, Negotiate) | the same box, measured on 2026-12-25, for Basic and Digest; the tab keeps the title before until the answer, and the password manager doesn't fill or save it; not for proxies and WebSockets | partly |
| 58 | Certificates | a warning page with "Advanced", from where one can go on to the site; the button "Turn on enhanced protection" | the page is the same without that button; there is no way on to the site | seen |
| 59 | A page that crashed | the sad tab, "Aw, Snap!" | the same | done |
