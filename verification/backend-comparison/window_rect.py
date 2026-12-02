"""Inspect an already launched, PID-bound MyGo player window on Windows."""

import argparse
import ctypes as c
from ctypes import wintypes as w
import json
import sys


def player_title_matches(title, native_player):
    if native_player:
        return title.endswith(" ・ Niconico Desktop MyGo") and not title.startswith("合成 HLS · ")
    return title.startswith("合成 HLS · master.m3u8")


def window_rect(pid, native_player=False):
    user = c.WinDLL("user32", use_last_error=True)
    dwm = c.WinDLL("dwmapi", use_last_error=True)
    callback_type = c.WINFUNCTYPE(w.BOOL, w.HWND, w.LPARAM)
    user.EnumWindows.argtypes = [callback_type, w.LPARAM]
    user.GetWindowThreadProcessId.argtypes = [w.HWND, c.POINTER(w.DWORD)]
    user.GetWindowTextW.argtypes = [w.HWND, w.LPWSTR, c.c_int]
    user.IsWindowVisible.argtypes = [w.HWND]
    user.IsIconic.argtypes = [w.HWND]
    user.GetWindowRect.argtypes = [w.HWND, c.POINTER(w.RECT)]
    user.GetClientRect.argtypes = [w.HWND, c.POINTER(w.RECT)]
    user.ClientToScreen.argtypes = [w.HWND, c.POINTER(w.POINT)]
    user.GetDpiForWindow.argtypes = [w.HWND]
    user.GetDpiForWindow.restype = w.UINT
    user.SetThreadDpiAwarenessContext.argtypes = [w.HANDLE]
    user.SetThreadDpiAwarenessContext.restype = w.HANDLE
    dwm.DwmGetWindowAttribute.argtypes = [w.HWND, w.DWORD, c.c_void_p, w.DWORD]
    windows = []

    @callback_type
    def match(hwnd, _):
        owner = w.DWORD()
        user.GetWindowThreadProcessId(hwnd, c.byref(owner))
        if owner.value == pid and user.IsWindowVisible(hwnd) and not user.IsIconic(hwnd):
            title = c.create_unicode_buffer(256)
            user.GetWindowTextW(hwnd, title, len(title))
            if player_title_matches(title.value, native_player):
                windows.append(hwnd)
        return True

    previous = user.SetThreadDpiAwarenessContext(w.HANDLE(-4))
    if not previous:
        raise c.WinError(c.get_last_error())
    try:
        if not user.EnumWindows(match, 0) or len(windows) != 1:
            kind = "loaded native player" if native_player else "fixed-quality fixture player"
            raise ValueError(f"expected one visible, non-minimized {kind} window for the supplied PID")
        hwnd = windows[0]
        outer, client, visible = w.RECT(), w.RECT(), w.RECT()
        origin = w.POINT()
        if not (user.GetWindowRect(hwnd, c.byref(outer)) and user.GetClientRect(hwnd, c.byref(client)) and
                user.ClientToScreen(hwnd, c.byref(origin))):
            raise c.WinError(c.get_last_error())
        if dwm.DwmGetWindowAttribute(hwnd, 9, c.byref(visible), c.sizeof(visible)) != 0:
            raise ValueError("DWM extended frame bounds unavailable")
        return {
            "window_dpi": user.GetDpiForWindow(hwnd) or None,
            "outer_xywh_px": [outer.left, outer.top, outer.right - outer.left, outer.bottom - outer.top],
            "client_xywh_px": [origin.x, origin.y, client.right - client.left, client.bottom - client.top],
            "dwm_visible_xywh_px": [visible.left, visible.top, visible.right - visible.left, visible.bottom - visible.top],
        }
    finally:
        user.SetThreadDpiAwarenessContext(previous)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pid", required=True, type=int)
    parser.add_argument("--native-player", action="store_true", help="select the normal native player after it opens the video")
    args = parser.parse_args()
    if sys.platform != "win32":
        parser.error("Windows is required")
    print(json.dumps(window_rect(args.pid, args.native_player)))
