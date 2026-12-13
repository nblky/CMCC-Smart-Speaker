// SPDX-License-Identifier: GPL-2.0-only
#include <alsa/asoundlib.h>
#include <alsa/pcm_external.h>
#include <stdbool.h>
#include <stdlib.h>
#include "user-eq.h"

struct media_pcm {
    snd_pcm_extplug_t ext;
    struct user_eq eq;
    bool duck_during_assist;
    snd_pcm_uframes_t frames_until_check;
    double gain, target_gain;
};

static bool assist_active(void)
{
    char phase[16];
    FILE *file = fopen("/run/cmcc-ha-data/voice-state", "r");
    if (!file) return false;
    bool read_phase = fscanf(file, "%15s", phase) == 1;
    fclose(file);
    if (!read_phase || (strcmp(phase, "listening") && strcmp(phase, "thinking") &&
                        strcmp(phase, "speaking"))) return false;

    int pid;
    file = fopen("/run/cmcc-ha/voice.pid", "r");
    if (!file) return false;
    bool read_pid = fscanf(file, "%d", &pid) == 1;
    fclose(file);
    if (!read_pid || pid <= 0) return false;

    // Disregard a phase left behind by a crashed voice process.
    char path[64], comm[32];
    snprintf(path, sizeof(path), "/proc/%d/comm", pid);
    file = fopen(path, "r");
    if (!file) return false;
    bool running = fgets(comm, sizeof(comm), file) && !strcmp(comm, "linux-voice-ass\n");
    fclose(file);
    return running;
}

static snd_pcm_sframes_t transfer(snd_pcm_extplug_t *ext,
        const snd_pcm_channel_area_t *dst, snd_pcm_uframes_t dst_offset,
        const snd_pcm_channel_area_t *src, snd_pcm_uframes_t src_offset,
        snd_pcm_uframes_t frames)
{
    struct media_pcm *pcm=ext->private_data;
    eq_update(&pcm->eq,frames);
    if (pcm->duck_during_assist) {
        if (frames >= pcm->frames_until_check) {
            pcm->target_gain = assist_active() ? 0.126 : 1.0; // −18 dB
            pcm->frames_until_check = ext->rate / 50;
        } else {
            pcm->frames_until_check -= frames;
        }
    }
    double attack_step = 50.0 / ext->rate;
    double release_step = 6.0 / ext->rate;
    for (snd_pcm_uframes_t i=0;i<frames;i++) {
        if (pcm->gain > pcm->target_gain) {
            pcm->gain = fmax(pcm->target_gain, pcm->gain - attack_step);
        } else if (pcm->gain < pcm->target_gain) {
            pcm->gain = fmin(pcm->target_gain, pcm->gain + release_step);
        }
        for (unsigned c=0;c<2;c++) {
            const char *in=(const char *)src[c].addr+src[c].first/8+(src_offset+i)*(src[c].step/8);
            char *out=(char *)dst[c].addr+dst[c].first/8+(dst_offset+i)*(dst[c].step/8);
            int16_t sample;
            memcpy(&sample,in,sizeof(sample));
            double y=eq_sample(&pcm->eq,c,sample) * pcm->gain;
            sample=(int16_t)lrint(fmax(-32768,fmin(32767,y)));
            memcpy(out,&sample,sizeof(sample));
        }
    }
    return frames;
}
static int reset(snd_pcm_extplug_t *ext)
{
    if (ext->rate!=44100 && ext->rate!=48000) return -EINVAL;
    struct media_pcm *pcm = ext->private_data;
    eq_init(&pcm->eq, ext->rate);
    pcm->frames_until_check = 0;
    pcm->target_gain = pcm->gain = pcm->duck_during_assist && assist_active() ? 0.126 : 1.0;
    return 0;
}
static int release(snd_pcm_extplug_t *ext)
{
    free(ext->private_data);
    return 0;
}
static const snd_pcm_extplug_callback_t callbacks={.transfer=transfer,.init=reset,.close=release};
SND_PCM_PLUGIN_DEFINE_FUNC(cmccusereq)
{
    snd_config_t *slave, *duck;
    if (stream!=SND_PCM_STREAM_PLAYBACK || snd_config_search(conf,"slave",&slave)<0) return -EINVAL;
    int duck_during_assist = 0;
    if (snd_config_search(conf, "duck_during_assist", &duck) >= 0) {
        duck_during_assist = snd_config_get_bool(duck);
        if (duck_during_assist < 0) return duck_during_assist;
    }
    struct media_pcm *p=calloc(1,sizeof(*p));
    if (!p) return -ENOMEM;
    p->duck_during_assist = duck_during_assist;
    p->ext=(snd_pcm_extplug_t){.version=SND_PCM_EXTPLUG_VERSION,.name="CMCC user equalizer",
        .callback=&callbacks,.private_data=p};
    int rc=snd_pcm_extplug_create(&p->ext,name,root,slave,stream,mode);
    if (rc<0) { free(p); return rc; }
    for (int slave_side=0;slave_side<2;slave_side++) {
        if (slave_side) {
            rc=snd_pcm_extplug_set_slave_param(&p->ext,SND_PCM_EXTPLUG_HW_FORMAT,SND_PCM_FORMAT_S16_LE);
            if (!rc) rc=snd_pcm_extplug_set_slave_param(&p->ext,SND_PCM_EXTPLUG_HW_CHANNELS,2);
        } else {
            rc=snd_pcm_extplug_set_param(&p->ext,SND_PCM_EXTPLUG_HW_FORMAT,SND_PCM_FORMAT_S16_LE);
            if (!rc) rc=snd_pcm_extplug_set_param(&p->ext,SND_PCM_EXTPLUG_HW_CHANNELS,2);
        }
        if (rc<0) { snd_pcm_extplug_delete(&p->ext); return rc; }
    }
    *pcmp=p->ext.pcm;
    return 0;
}
SND_PCM_PLUGIN_SYMBOL(cmccusereq);
