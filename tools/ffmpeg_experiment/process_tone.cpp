// Test-only. Capture the synthetic MyGo parent process tree, and print timing
// scalars only. Process activation follows the V test and Microsoft WASAPI.
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>

class ToneDetector {
public:
    static constexpr unsigned rate = 44100, block = rate / 100;
    static constexpr double pi = 3.141592653589793;
    void reset() {
        offset = accepted = quiet = 0;
        active = false;
        for (auto &s : channels) s = {};
    }
    template <class Emit>
    void frame(short left, short right, std::uint64_t qpc, Emit emit) {
        if (!offset) start = qpc;
        const double phase = (2 * pi * 880 / rate) * offset;
        const double sn = std::sin(phase), cs = std::cos(phase);
        const double pcm[] = {double(left), double(right)};
        for (unsigned i = 0; i < 2; i++) {
            auto &s = channels[i];
            s.power += pcm[i] * pcm[i];
            s.sinTerm += pcm[i] * sn;
            s.cosTerm += pcm[i] * cs;
        }
        if (++offset != block) return;
        bool tone = false;
        for (auto &s : channels) {
            const double narrow = 2 * (s.sinTerm * s.sinTerm + s.cosTerm * s.cosTerm) / block;
            tone = tone || (narrow > 200.0 * 200.0 * block && narrow > .65 * s.power);
            s = {};
        }
        offset = 0;
        if (tone) {
            quiet = 0;
            if (!accepted++) first = start;
            if (!active && accepted >= 2) {
                emit(first);
                active = true;
            }
        } else {
            accepted = 0;
            if (active && ++quiet >= 3) active = false;
        }
    }
private:
    struct Channel { double power = 0, sinTerm = 0, cosTerm = 0; };
    Channel channels[2]{};
    unsigned offset = 0, accepted = 0, quiet = 0;
    bool active = false;
    std::uint64_t start = 0, first = 0;
};

static int self_test() {
    ToneDetector detector;
    unsigned events = 0;
    std::uint64_t onsets[3]{};
    const unsigned block = ToneDetector::block;
    for (unsigned i = 0; i < block * 40; i++) {
        unsigned window = i / block;
        int frequency = window >= 7 && window < 15 ? 880 : window >= 20 && window < 29 ? 440 :
            window >= 32 && window < 39 ? 880 : 0;
        short sample = static_cast<short>(3000 * std::sin(2 * ToneDetector::pi * frequency * i / ToneDetector::rate));
        detector.frame(sample, -sample, 100000 + (std::uint64_t(i) * 10000000) / ToneDetector::rate,
            [&](std::uint64_t qpc) { if (events < 3) onsets[events] = qpc; ++events; });
    }
    if (events != 2 || onsets[0] != 800000 || onsets[1] != 3300000) return 1;
    std::puts("PASS: two 880 Hz onsets, rejected 440 Hz and silence");
    return 0;
}

#ifdef _WIN32
#include <windows.h>
#include <audioclient.h>
#include <audioclientactivationparams.h>
#include <mmdeviceapi.h>
#include <tlhelp32.h>
#include <wrl.h>
#include <cstring>

using Microsoft::WRL::ComPtr;

struct ActivationNotice final : Microsoft::WRL::RuntimeClass<
    Microsoft::WRL::RuntimeClassFlags<Microsoft::WRL::ClassicCom>,
    IActivateAudioInterfaceCompletionHandler, Microsoft::WRL::FtmBase> {
    const HANDLE ready = CreateEventW(nullptr, FALSE, FALSE, nullptr);
    ComPtr<IUnknown> activated;
    HRESULT status = E_PENDING;

    ~ActivationNotice() { if (ready != nullptr) CloseHandle(ready); }

    IFACEMETHODIMP ActivateCompleted(IActivateAudioInterfaceAsyncOperation *request) override {
        HRESULT deviceStatus = E_FAIL;
        const HRESULT callbackStatus = request->GetActivateResult(&deviceStatus, activated.GetAddressOf());
        status = FAILED(callbackStatus) ? callbackStatus : deviceStatus;
        SetEvent(ready);
        return S_OK;
    }
};

static int unavailable(const char *stage, HRESULT hr) {
    std::fprintf(stderr, "unverified: %s HRESULT=0x%08lx\n", stage, static_cast<unsigned long>(hr));
    return 1;
}

static DWORD fixture_parent_pid() {
    const HANDLE snapshot = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
    if (snapshot == INVALID_HANDLE_VALUE) return 0;
    PROCESSENTRY32W entry{};
    entry.dwSize = sizeof(entry);
    DWORD parent = 0;
    for (BOOL ok = Process32FirstW(snapshot, &entry); ok; ok = Process32NextW(snapshot, &entry)) {
        if (entry.th32ProcessID == GetCurrentProcessId()) {
            parent = entry.th32ParentProcessID;
            break;
        }
    }
    if (parent != 0) {
        bool fixture = false;
        for (BOOL ok = Process32FirstW(snapshot, &entry); ok; ok = Process32NextW(snapshot, &entry)) {
            if (entry.th32ProcessID == parent) {
                fixture = _wcsicmp(entry.szExeFile, L"mygo-ffmpeg-gpu-fixture.test.exe") == 0;
                break;
            }
        }
        if (!fixture) parent = 0;
    }
    CloseHandle(snapshot);
    return parent;
}

static int capture(DWORD pid) {
    auto completion = Microsoft::WRL::Make<ActivationNotice>();
    if (!completion || !completion->ready) return unavailable("activation event", E_OUTOFMEMORY);
    AUDIOCLIENT_ACTIVATION_PARAMS params{};
    params.ActivationType = AUDIOCLIENT_ACTIVATION_TYPE_PROCESS_LOOPBACK;
    params.ProcessLoopbackParams.TargetProcessId = pid;
    params.ProcessLoopbackParams.ProcessLoopbackMode = PROCESS_LOOPBACK_MODE_INCLUDE_TARGET_PROCESS_TREE;
    PROPVARIANT property{};
    property.vt = VT_BLOB;
    property.blob.cbSize = sizeof(params);
    property.blob.pBlobData = reinterpret_cast<BYTE *>(&params);
    ComPtr<IActivateAudioInterfaceAsyncOperation> operation;
    auto hr = ActivateAudioInterfaceAsync(VIRTUAL_AUDIO_DEVICE_PROCESS_LOOPBACK,
        __uuidof(IAudioClient), &property, completion.Get(), &operation);
    if (FAILED(hr)) return unavailable("process activation", hr);
    if (WaitForSingleObject(completion->ready, 3000) != WAIT_OBJECT_0)
        return unavailable("process activation wait", HRESULT_FROM_WIN32(ERROR_TIMEOUT));
    if (FAILED(completion->status)) return unavailable("process activation result", completion->status);
    if (!completion->activated) return unavailable("process activation interface", E_NOINTERFACE);
    ComPtr<IAudioClient> client;
    hr = completion->activated.As(&client);
    if (FAILED(hr)) return unavailable("process audio client", hr);
    WAVEFORMATEX fmt{WAVE_FORMAT_PCM, 2, ToneDetector::rate, 4 * ToneDetector::rate, 4, 16, 0};
    hr = client->Initialize(AUDCLNT_SHAREMODE_SHARED, AUDCLNT_STREAMFLAGS_LOOPBACK |
        AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM, 0, 0, &fmt, nullptr);
    if (FAILED(hr)) return unavailable("process capture initialization", hr);
    ComPtr<IAudioCaptureClient> input;
    hr = client->GetService(IID_PPV_ARGS(&input));
    if (FAILED(hr)) return unavailable("process capture service", hr);
    hr = client->Start();
    if (FAILED(hr)) return unavailable("process capture start", hr);
    std::puts("READY");
    std::fflush(stdout);

    auto emit = [](std::uint64_t stamp) { std::printf("TONE %llu\n", static_cast<unsigned long long>(stamp)); };
    ToneDetector detector;
    unsigned packets = 0, invalid = 0, gaps = 0;
    const HANDLE control = GetStdHandle(STD_INPUT_HANDLE);
    const auto until = GetTickCount64() + 240000;
    while (SUCCEEDED(hr) && GetTickCount64() < until) {
        DWORD bytes = 0;
        if (!PeekNamedPipe(control, nullptr, 0, nullptr, &bytes, nullptr) || bytes) break;
        UINT32 pending = 0;
        while (SUCCEEDED(hr = input->GetNextPacketSize(&pending)) && pending) {
            BYTE *buffer = nullptr;
            UINT32 count = 0;
            DWORD flags = 0;
            UINT64 qpc = 0;
            hr = input->GetBuffer(&buffer, &count, &flags, nullptr, &qpc);
            if (FAILED(hr) || !count) break;
            ++packets;
            if (flags & AUDCLNT_BUFFERFLAGS_DATA_DISCONTINUITY) {
                ++gaps;
                detector.reset();
            }
            if (!qpc || (flags & AUDCLNT_BUFFERFLAGS_TIMESTAMP_ERROR)) {
                ++invalid;
                detector.reset();
            } else {
                const auto *pcm = (flags & AUDCLNT_BUFFERFLAGS_SILENT) ? nullptr : reinterpret_cast<const short *>(buffer);
                for (UINT32 frame = 0; frame < count; ++frame) {
                    detector.frame(pcm ? pcm[2 * frame] : 0, pcm ? pcm[2 * frame + 1] : 0,
                                   qpc + (UINT64(frame) * 10000000) / ToneDetector::rate, emit);
                }
            }
            hr = input->ReleaseBuffer(count);
        }
        Sleep(5);
    }
    const auto stopped = client->Stop();
    if (FAILED(hr)) return unavailable("process sample retrieval", hr);
    if (FAILED(stopped)) return unavailable("process capture stop", stopped);
    std::printf("DONE %u %u %u\n", packets, invalid, gaps);
    return 0;
}

int main(int argc, char **argv) {
    if (argc == 2 && std::strcmp(argv[1], "--self-test") == 0) return self_test();
    if (argc != 2) return 1;
    char *end = nullptr;
    const DWORD pid = std::strtoul(argv[1], &end, 10);
    if (!pid || *end || pid != fixture_parent_pid()) return 1;
    const auto hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    if (FAILED(hr)) return unavailable("COM", hr);
    int result = capture(pid);
    CoUninitialize();
    return result;
}
#else
int main() { return self_test(); }
#endif
