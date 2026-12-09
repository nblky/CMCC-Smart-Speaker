// SPDX-License-Identifier: GPL-2.0-only
/* Local CAE input is eight interleaved S16_LE samples at 16 kHz. */
#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

struct outputs {
    FILE *pcm;
    FILE *events;
    int xiaoyan;
};

static void emit_wake(struct outputs *out, short angle, short beam, short score)
{
    fprintf(out->events, "WAKE %d %d %d\n", angle >= 0 && angle <= 360 ? angle % 360 : -1, beam, score);
    fflush(out->events);
}

static void on_wake(short angle, short channel, float power, short score, short beam,
                    char *message, void *extra, void *context)
{
    struct outputs *out = context;
    if (out->xiaoyan) {
        /* The verified SL1 resource advertises one keyword, 晓言. */
        emit_wake(out, angle, beam, score);
        return;
    }
    if (!message)
        return;
    /* The configured IVW resource can hold multiple wake words. */
    const char *value = strstr(message, "\"keyword\"");
    if (!value || !(value = strchr(value, ':')))
        return;
    value++;
    value += strspn(value, " \t\r\n");
    if (*value++ != '"')
        return;
    char word[96];
    size_t count = 0;
    while (*value && *value != '"' && count < sizeof(word)-1) {
        if (*value != ' ' && *value != '\t')
            word[count++] = *value;
        value++;
    }
    word[count] = 0;
    if (*value == '"' && (!strcasecmp(word, "ding1dong1ding1dong1") || !strcmp(word, "叮咚叮咚")))
        emit_wake(out, angle, beam, score);
}

static void on_audio(const void *pcm, unsigned size, int type, const void *meta, void *context)
{
    struct outputs *out = context;
    if (out->pcm && pcm && size)
        fwrite(pcm, 1, size, out->pcm);
}

static void ignore_audio(const void *pcm, unsigned size, int type, const void *meta, void *context) {}

int main(int argc, char **argv)
{
    const int xiaoyan = argc > 1 && !strcmp(argv[1], "--xiaoyan");
    if (xiaoyan) { --argc; ++argv; }
    if (argc != 2 && argc != 3) {
        fprintf(stderr, "usage: sl1-cae [--xiaoyan] RESOURCE [BEAM.pcm] < eight-channel.s16\n");
        return 2;
    }
    struct outputs out = {.events = fdopen(dup(STDOUT_FILENO), "w"), .xiaoyan = xiaoyan};
    if (!out.events || dup2(STDERR_FILENO, STDOUT_FILENO) < 0)
        return 1;
    if (argc == 3 && !(out.pcm = fopen(argv[2], "wb")))
        return 1;
    /* The stock application supplies these symbols through its libcurl dependency. */
    if (!dlopen("libcurl.so.4", RTLD_NOW | RTLD_GLOBAL)) {
        fprintf(stderr, "%s\n", dlerror());
        return 1;
    }
    void *lib = dlopen("libcae.so", RTLD_NOW | RTLD_LOCAL);
    if (!lib) { fprintf(stderr, "%s\n", dlerror()); return 1; }
    int (*create)(void **, const char *, typeof(on_wake)*, typeof(on_audio)*,
                  typeof(on_audio)*, const char *, void *) = dlsym(lib, "CAENew");
    int (*feed)(void *, const void *, unsigned) = dlsym(lib, "CAEAudioWrite");
    int (*beam)(void *, int) = dlsym(lib, "CAESetRealBeam");
    int (*destroy)(void *) = dlsym(lib, "CAEDestroy");
    if (!create || !feed || !destroy || !beam)
        return 1;
    void *engine = NULL;
    int rc = create(&engine, argv[1], on_wake, ignore_audio, on_audio, NULL, &out);
    if (rc || !engine) { fprintf(stderr, "CAENew %d\n", rc); return 1; }
    if (argc == 3) beam(engine, 0);
    int16_t raw[256 * 8];
    uint32_t tagged[256 * 8];
    fprintf(stderr, "SL1 resource loaded\n");
    size_t n;
    while ((n = fread(raw, sizeof(*raw), 256 * 8, stdin)) > 0) {
        if (n % 8) { rc = 1; break; }
        for (size_t i = 0; i < n; i++)
            tagged[i] = ((uint32_t)(uint16_t)raw[i] << 16) | ((i % 8 + 1) << 8);
        rc = feed(engine, tagged, n * sizeof(*tagged));
        if (rc) { fprintf(stderr, "CAEAudioWrite %d\n", rc); break; }
    }
    destroy(engine);
    if (ferror(stdin) || (out.pcm && fclose(out.pcm))) rc = 1;
    return rc == 10105 ? 77 : rc != 0;
}
