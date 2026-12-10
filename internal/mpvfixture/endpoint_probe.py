"""Return only the HRESULT for the playback endpoint mpv requests on Windows."""
import ctypes as c
from uuid import UUID


def guid(value):
    return (c.c_ubyte * 16).from_buffer_copy(UUID(value).bytes_le)


def method(obj, slot, result, *args):
    table = c.cast(obj, c.POINTER(c.POINTER(c.c_void_p))).contents
    return c.WINFUNCTYPE(result, c.c_void_p, *args)(table[slot])


def endpoint():
    hr, ptr, out = c.c_long, c.c_void_p, c.POINTER(c.c_void_p)
    ole = c.WinDLL("ole32")
    ole.CoInitializeEx.argtypes = [ptr, c.c_ulong]
    ole.CoInitializeEx.restype = hr
    ole.CoCreateInstance.argtypes = [ptr, ptr, c.c_ulong, ptr, out]
    ole.CoCreateInstance.restype = hr
    ole.CoUninitialize.argtypes, ole.CoUninitialize.restype = [], None
    result = ole.CoInitializeEx(None, 0)
    if result < 0:
        return result
    enumerator, device = ptr(), ptr()
    try:
        result = ole.CoCreateInstance(guid("bcde0395-e52f-467c-8e3d-c4579291692e"), None, 1,
                                      guid("a95664d2-9614-4f35-a746-de8db63617e6"), c.byref(enumerator))
        if result < 0:
            raise RuntimeError("endpoint enumerator creation failed (%08x)" % (result & 0xffffffff))
        # IMMDeviceEnumerator::GetDefaultAudioEndpoint(eRender, eMultimedia).
        # Read neither the device name nor its ID. Obtain no capture endpoint.
        return method(enumerator, 4, hr, c.c_int, c.c_int, out)(enumerator, 0, 1, c.byref(device))
    finally:
        if device:
            method(device, 2, c.c_ulong)(device)
        if enumerator:
            method(enumerator, 2, c.c_ulong)(enumerator)
        ole.CoUninitialize()


if __name__ == "__main__":
    print("%08x" % (endpoint() & 0xffffffff))
