// SPDX-License-Identifier: GPL-2.0-only
// Build-time ARM64 CPU graph optimization. Only the resulting .ort goes on NAND.
#include <stdio.h>
#include "onnxruntime_c_api.h"

#define CHECK(call) do {                                      \
    OrtStatus *status = api->call;                            \
    if (status) {                                             \
        fprintf(stderr, "%s\n", api->GetErrorMessage(status)); \
        api->ReleaseStatus(status);                           \
        return 1;                                             \
    }                                                         \
} while (0)

int main(int argc, char **argv) {
    if (argc != 3) return 2;
    const OrtApi *api = OrtGetApiBase()->GetApi(ORT_API_VERSION);
    if (!api) return 1;
    OrtEnv *env;
    OrtSessionOptions *options;
    OrtSession *session;
    CHECK(CreateEnv(ORT_LOGGING_LEVEL_WARNING, "cmcc-kws", &env));
    CHECK(CreateSessionOptions(&options));
    CHECK(SetIntraOpNumThreads(options, 1));
    CHECK(SetSessionGraphOptimizationLevel(options, ORT_ENABLE_EXTENDED));
    CHECK(SetOptimizedModelFilePath(options, argv[2]));
    CHECK(CreateSession(env, argv[1], options, &session));
    api->ReleaseSession(session);
    api->ReleaseSessionOptions(options);
    api->ReleaseEnv(env);
    return 0;
}
