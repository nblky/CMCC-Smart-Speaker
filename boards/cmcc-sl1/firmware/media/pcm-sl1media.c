// SPDX-License-Identifier: GPL-2.0-only
#include <alsa/asoundlib.h>
#include <alsa/pcm_external.h>
#include <stdlib.h>
#include "sl1-speaker.h"

struct media_pcm { snd_pcm_extplug_t ext; struct speaker speaker; };

static snd_pcm_sframes_t transfer(snd_pcm_extplug_t *ext,
        const snd_pcm_channel_area_t *dst, snd_pcm_uframes_t dst_offset,
        const snd_pcm_channel_area_t *src, snd_pcm_uframes_t src_offset,
        snd_pcm_uframes_t frames)
{
    struct media_pcm *pcm=ext->private_data;
    speaker_update(&pcm->speaker,frames);
    for (snd_pcm_uframes_t i=0;i<frames;i++) {
        speaker_frame(&pcm->speaker);
        for (unsigned c=0;c<2;c++) {
            const char *in=(const char *)src[c].addr+src[c].first/8+(src_offset+i)*(src[c].step/8);
            char *out=(char *)dst[c].addr+dst[c].first/8+(dst_offset+i)*(dst[c].step/8);
            int16_t sample;
            memcpy(&sample,in,sizeof(sample));
            double y=speaker_sample(&pcm->speaker,c,sample);
            sample=(int16_t)lrint(fmax(-32768,fmin(32767,y)));
            memcpy(out,&sample,sizeof(sample));
        }
    }
    return frames;
}
static int reset(snd_pcm_extplug_t *ext)
{
    if (ext->rate!=44100) return -EINVAL;
    speaker_init(&((struct media_pcm *)ext->private_data)->speaker);
    return 0;
}
static int release(snd_pcm_extplug_t *ext)
{
    free(ext->private_data);
    return 0;
}
static const snd_pcm_extplug_callback_t callbacks={.transfer=transfer,.init=reset,.close=release};
SND_PCM_PLUGIN_DEFINE_FUNC(sl1media)
{
    snd_config_t *slave;
    if (stream!=SND_PCM_STREAM_PLAYBACK || snd_config_search(conf,"slave",&slave)<0) return -EINVAL;
    struct media_pcm *p=calloc(1,sizeof(*p));
    if (!p) return -ENOMEM;
    p->ext=(snd_pcm_extplug_t){.version=SND_PCM_EXTPLUG_VERSION,.name="SL1 speaker",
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
SND_PCM_PLUGIN_SYMBOL(sl1media);
