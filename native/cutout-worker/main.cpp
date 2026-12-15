// One process per image. Only the parent decodes images and handles user paths.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define ORT_API_MANUAL_INIT
#include <windows.h>
#include <onnxruntime_cxx_api.h>
#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <string>
#include <vector>

namespace {
#if defined(CUTOUT_U2NET)
constexpr int side = 320, outputs = 7;
constexpr const char *inputName = "input.1", *outputName = "1959";
#else
constexpr int side = 1024;
constexpr const char *inputName = "input_image", *outputName = "output_image";
#if defined(CUTOUT_ISNET)
constexpr int outputs = 12;
#else
constexpr int outputs = 1;
#endif
#endif
constexpr size_t pixels = side * side;
constexpr uint32_t magic = 0x31545543; // CUT1
#pragma pack(push, 1)
struct Header {
    uint32_t tag;
    uint16_t version, kind;
    uint64_t task;
    uint32_t size;
};
#pragma pack(pop)
static_assert(sizeof(Header) == 20);
enum Kind : uint16_t { Start = 1, Ready, Input, Output };

bool transfer(bool write, void* buf, DWORD size) {
    HANDLE pipe = GetStdHandle(write ? STD_OUTPUT_HANDLE : STD_INPUT_HANDLE);
    auto p = static_cast<unsigned char*>(buf);
    while (size) {
        DWORD n = 0;
        BOOL ok = write ? WriteFile(pipe, p, size, &n, nullptr)
                        : ReadFile(pipe, p, size, &n, nullptr);
        if (!ok || !n) return false;
        p += n;
        size -= n;
    }
    return true;
}

bool header(bool write, Kind kind, uint64_t task, uint32_t size) {
    Header expected{magic, 1, kind, task, size}, h = expected;
    return transfer(write, &h, sizeof(h)) && !memcmp(&h, &expected, sizeof(h));
}

bool tensor(const Ort::TypeInfo& info, int channels) {
    if (info.GetONNXType() != ONNX_TYPE_TENSOR) return false;
    auto t = info.GetTensorTypeAndShapeInfo();
    return t.GetElementType() == ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT &&
        t.GetShape() == std::vector<int64_t>{1, channels, side, side};
}

int run() {
    Header h{};
    if (!transfer(false, &h, sizeof(h)) || h.tag != magic || h.version != 1 ||
        h.kind != Start || !h.task || h.size != 0) return 2;
    std::wstring dir(32768, 0);
    DWORD n = GetModuleFileNameW(nullptr, dir.data(), static_cast<DWORD>(dir.size()));
    if (!n || n >= dir.size()) return 3;
    dir.resize(n);
    dir.resize(dir.find_last_of(L'\\') + 1);
    if (!SetDefaultDllDirectories(LOAD_LIBRARY_SEARCH_SYSTEM32)) return 3;
    auto dll = LoadLibraryExW((dir + L"onnxruntime.dll").c_str(), nullptr, LOAD_LIBRARY_SEARCH_SYSTEM32);
    if (!dll) return 3;
    auto get = reinterpret_cast<decltype(&OrtGetApiBase)>(GetProcAddress(dll, "OrtGetApiBase"));
    if (!get || strcmp(get()->GetVersionString(), "1.23.2")) return 3;
    auto api = get()->GetApi(ORT_API_VERSION);
    if (!api) return 3;
    Ort::InitApi(api);
    Ort::Env env(ORT_LOGGING_LEVEL_FATAL, "cutout");
    env.DisableTelemetryEvents();
    Ort::SessionOptions opts;
    opts.SetIntraOpNumThreads(static_cast<int>(std::min<DWORD>(4, GetActiveProcessorCount(ALL_PROCESSOR_GROUPS))));
    opts.SetExecutionMode(ORT_SEQUENTIAL);
    opts.DisableCpuMemArena();
    opts.DisableMemPattern();
    Ort::Session session(env, (dir + L"model.onnx").c_str(), opts);
    Ort::AllocatorWithDefaultOptions alloc;
    const char *input = inputName, *output = outputName;
    if (session.GetInputCount() != 1 || session.GetOutputCount() != outputs ||
        strcmp(session.GetInputNameAllocated(0, alloc).get(), input) ||
        strcmp(session.GetOutputNameAllocated(0, alloc).get(), output) ||
        !tensor(session.GetInputTypeInfo(0), 3) || !tensor(session.GetOutputTypeInfo(0), 1)) return 4;
    std::vector<float> rgb(pixels * 3);
    constexpr DWORD bytes = pixels * sizeof(float);
    if (!header(true, Ready, h.task, 0) || !header(false, Input, h.task, bytes * 3) ||
        !transfer(false, rgb.data(), bytes * 3)) return 2;

    std::array<int64_t, 4> shape{1, 3, side, side};
    auto cpu = Ort::MemoryInfo::CreateCpu(OrtArenaAllocator, OrtMemTypeDefault);
    auto image = Ort::Value::CreateTensor<float>(cpu, rgb.data(), rgb.size(), shape.data(), shape.size());
    Ort::RunOptions options;
    auto result = session.Run(options, &input, &image, 1, &output, 1);
    if (result.size() != 1 || !tensor(result[0].GetTypeInfo(), 1)) return 4;
    float* mask = result[0].GetTensorMutableData<float>();
    for (size_t i = 0; i < pixels; ++i) {
        const float x = mask[i];
        if (!std::isfinite(x)) return 4;
        if (outputs == 1) {
            const float e = std::exp(-std::abs(x));
            mask[i] = (x < 0 ? e : 1.f) / (1.f + e);
        } else {
            // Fused sigmoid can overshoot by float rounding near saturation.
            if (x < -1.e-6f || x > 1.000001f) return 6;
            mask[i] = std::clamp(x, 0.f, 1.f);
        }
    }
    return header(true, Output, h.task, bytes) && transfer(true, mask, bytes) ? 0 : 2;
}
}

int main() {
    SetErrorMode(SEM_FAILCRITICALERRORS | SEM_NOGPFAULTERRORBOX);
    try { return run(); } catch (...) { return 5; }
}
