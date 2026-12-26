# Partial refresh

`upload -state FILE` keeps the shown frame in FILE. The next upload with the same FILE sends only
the change, as a partial refresh with no full flash, when the display allows it: a 1-bit panel,
pipe write, and `partial_update` in the config. Else it sends a full frame. FILE uses the
py-opendisplay state format. On the tested display, a full frame takes 6.3 s and a partial
refresh 3.7 s through `serve`. The same frame again sends nothing (0.2 s).
After a reboot (the advert reboot flag), the same frame goes again in full, because the panel shows
the boot screen. The flag can stay set for up to 60 s after the next connect, so a quick second
upload can also go full. FILE is empty while a frame goes out, so a stopped upload leaves no state.
An upload by another program, without FILE, makes FILE stale: delete FILE after it, or use `-verify`.
With `-verify`, the display checks what it shows when the image did not change, and gets the full
frame when it shows something else. The check is a partial refresh: on the tested display, which
refreshes only the whole panel, an unchanged upload takes 17 to 20 s in place of 11 s.
After 5 partial refreshes in a row, the next upload sends a full frame (`-full-after N`; 0 never
does). In a webcam test, partial refreshes faded the black by 6 to 12 percent, and the ghost that a
later full refresh showed grew with the chain: about 1 percent after 2 partials, 3 percent after 10.

Only uploads with FILE may change the panel. After an upload without it, delete FILE: when the new
frame equals the frame in a stale FILE, nothing is sent, because the display cannot report what it
shows. A display that shows another frame refuses a partial, and the upload then sends a full frame.
