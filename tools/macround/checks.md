Checks after an install, on the Mac. Only when its owner says that it is free.
Look before each click. Save the log and dmesg first (save FOLDER).
SRV is the PC's test server, http://192.168.4.37:8952/

BEFORE THE INSTALL
  [ ] the owner said that the Mac is free, and the full tests of the commit passed
  [ ] backup; no visits older than 90 days in it (if not 0: stop and tell)
  [ ] an older build still opens a copy of the database that the new one has used
  [ ] tools/macround/checks.html is on SRV

ON ITS OWN PAGES (no web site)
  [ ] SRV checks.html: its title says that all checks are ok; Gomium stays open
  [ ] text of checks.html to a terminal: by keys and by the right-click menu
  [ ] text of a terminal to checks.html's area and to the address bar: by keys and by menu
  [ ] checks.html's button Copy the old way, then paste in a terminal
  [ ] a click in a terminal that shakes a little copies nothing
  [ ] checks.html's file field opens GoDeep's own dialog; the page shows name and size
  [ ] SRV rtc.html: "connected" and "hello" on both sides
  [ ] made-up login on a local page: the question to save is at the right, under the
      address; filled in at the next visit; a script reads "" until a click or a key
  [ ] chrome://password-manager: shows, copies, edits, deletes, exports, imports made-up logins
  [ ] Cmd+Shift+J, Cmd+Option+L, Cmd+Shift+W, then Cmd+Shift+T
  [ ] selftest TestLoopback, TestVP9, TestEndlessWasm: one at a time, by name
  [ ] wasmstop (this program's): "wasmstop: PASS" within 40 s; else it stays off
  [ ] settings ls names the same identity after two starts; no new "this server is"

THE APP MENU AND ITS PAGES (since 35944c52; 118833e6 lacks them)
  [ ] the three-dots menu opens; typing "book" in it finds the bookmarks
  [ ] a click on the star; a click on the profile button
  [ ] history (Cmd+H or Ctrl+H, whichever it has here) in a window narrower than
      1023 px: its menu button opens the side list
  [ ] chrome://downloads opens
      (no pictures of the owner's bookmarks, history or profile in shared places)

SITE SETTINGS (since d1414ae3; 118833e6 lacks them)
  [ ] chrome://settings/content shows recent activity; a permission's page; Add a site
  [ ] SRV's own page there: Reset permissions and Delete data (only SRV's, never a
      site of the owner's)
  [ ] a local page that opens a pop-up by itself: "Pop-up blocked" slides out beside the
      icon for about 3 s; a click opens the bubble
  [ ] an address typed, then Enter: the chip before it is the page's, no magnifier

EVENTS AND BOOKMARKS (since 01ad48a8 and 45913fd2; 118833e6 lacks them)
  [ ] checks.html: Click: order says "1 m1 2 m2 (ok)"; Click: link says it followed
  [ ] chrome://bookmarks: a double click on a folder opens it, also after a made-up
      bookmark was cut

KEYS (quietly, and only while nobody listens to something)
  [ ] mute, quieter, louder, held; also over a full-screen window; the tap is heard
  [ ] brightness shows its bar
  [ ] play/pause pauses and plays a local page's sound (player.html)
  [ ] with nothing loaded, play/pause does nothing
  [ ] the Player gets the keys while it plays and the page is paused

WHAT THE MAC HAD BEFORE (seen there up to 634fd95f): it must still be there
  [ ] the version isn't older than the one that ran: compare with status before
  [ ] dmesg: "boothealth: boot confirmed healthy"; after a one-time start also "latest
      isn't ..., which runs: no snapshot", and godeep/lastgood/commit is as it was
  [ ] the Dock shows, with a dot under what runs; hotcorners' settings are as they were
  [ ] Control Center, Notification Center and the bar's menus open and close
  [ ] the first terminal takes the left half; Gomium opens in the right half
  [ ] Tailscale and Local Network: their state is as before (don't sign in or out, and
      keep the sign-in link in the log private)
  [ ] a video plays smoothly, and its controls don't flicker (a local page)
  [ ] by the owner: a short lid close, then open

BY THE OWNER'S HAND: watch, don't open these pages by program
  [ ] github.com: "Copy raw file" and a code block's button, then paste in a terminal
      (navigator.clipboard needs https, so SRV can't show it)
  [ ] YouTube watch page, dark theme, 30 s: the paint time in "gomium: window" lines of
      dmesg is a few tens of ms (it was 378 to 879); above 100: send the lines to the
      YouTube thread, with normal size or theater mode
  [ ] YouTube: sound starts by itself; no flicker while choosing a video
  [ ] only after 1b73d08e, once mediaCapabilities answers as Chromium 162: when the
      owner opens a video, which codec YouTube takes (it may be VP9 now, not AV1) and
      its pictures per second; VP9 runs for several minutes without the resets of
      12-24. Save dmesg and the debug log right after; after a reset the *.prev files first
  [ ] rest the mouse on the player until the controls go, move it a little: the button
      under it lights up with its tooltip, each time
  [ ] scroll YouTube's home page with the mouse at rest: the card under it changes
  [ ] a Google search, with the last input by program more than 3 minutes ago

AFTERWARDS
  [ ] Gomium is open in chromium162; log and dmesg saved to godeep-private
  [ ] native dates in the progress table only for what was seen
