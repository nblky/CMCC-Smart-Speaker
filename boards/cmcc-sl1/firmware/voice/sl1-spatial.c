// SPDX-License-Identifier: GPL-2.0-only
/* Two known far-field directions calibrate the SL1 channel order and orientation. */
#include <errno.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

enum { MICS=6, PAIRS=15, FRAME=320, MAX_LAG=12 };
struct axis { double lag[PAIRS], rms[MICS]; };
struct observation { struct axis axis; double coherence; };

static int observe(const int16_t pcm[FRAME][MICS], struct observation *obs)
{
    double sig[MICS][FRAME] = {{0}};
    for (int m=0; m<MICS; m++) {
        double energy=0;
        for (int i=1; i<FRAME; i++) {
            sig[m][i] = pcm[i][m] - .85 * pcm[i-1][m];
            energy += sig[m][i]*sig[m][i];
        }
        obs->axis.rms[m] = sqrt(energy/FRAME);
        if (obs->axis.rms[m] < 35) return 0;
    }
    int pair=0;
    obs->coherence=0;
    for (int a=0; a<MICS; a++) for (int b=a+1; b<MICS; b++,pair++) {
        double c[2*MAX_LAG+1];
        int peak=MAX_LAG;
        for (int j=0;j<=2*MAX_LAG;j++) {
            double ab=0, aa=1, bb=1;
            for (int i=MAX_LAG+1;i<FRAME-MAX_LAG;i+=2) {
                double x=sig[a][i],y=sig[b][i+j-MAX_LAG];
                aa+=x*x; bb+=y*y; ab+=x*y;
            }
            c[j]=ab/sqrt(aa*bb);
        }
        for (int j=0;j<=2*MAX_LAG;j++) if (c[j]>c[peak]) peak=j;
        double delta=0;
        if (peak>0 && peak<2*MAX_LAG) {
            double denom=2*(2*c[peak]-c[peak-1]-c[peak+1]);
            if (denom>1e-6) delta=(c[peak+1]-c[peak-1])/denom;
        }
        obs->axis.lag[pair]=peak-MAX_LAG+delta;
        obs->coherence+=c[peak]/PAIRS;
    }
    return obs->coherence >= .60;
}

static int calibration(const char *path)
{
    int16_t pcm[FRAME][MICS];
    struct axis sum={0};
    unsigned accepted=0;
    for (unsigned i=0;i<250 && fread(pcm,sizeof(pcm),1,stdin)==1;i++) {
        struct observation obs;
        if (!observe(pcm,&obs)) continue;
        for (int j=0;j<PAIRS;j++) sum.lag[j]+=obs.axis.lag[j];
        for (int m=0;m<MICS;m++) sum.rms[m]+=obs.axis.rms[m];
        accepted++;
    }
    if (accepted<20) { fprintf(stderr,"Too few coherent speech frames: %u\n",accepted); return 1; }
    char tmp[512];
    if (snprintf(tmp,sizeof(tmp),"%s.tmp.XXXXXX",path)>=(int)sizeof(tmp)) return 1;
    int fd=mkstemp(tmp);
    if (fd<0) return 1;
    FILE *f=fdopen(fd,"w");
    if (!f) { close(fd); unlink(tmp); return 1; }
    for (int j=0;j<PAIRS;j++) fprintf(f,"%.4f ",sum.lag[j]/accepted);
    for (int m=0;m<MICS;m++) fprintf(f,"%.4f ",sum.rms[m]/accepted);
    fputc('\n',f);
    if (ferror(f) || fclose(f) || rename(tmp,path)) { unlink(tmp); return 1; }
    fprintf(stderr,"calibrated %u coherent 20 ms frames\n",accepted);
    return 0;
}

static int load_axis(const char *name, struct axis *axis)
{
    const char *dir=getenv("SL1_CAL_DIR");
    if (!dir) dir="/run/sl1-cal";
    char path[512];
    snprintf(path,sizeof(path),"%s/%s",dir,name);
    FILE *f=fopen(path,"r");
    if (!f) return 0;
    int ok=1;
    for (int j=0;j<PAIRS;j++)
        if (fscanf(f,"%lf",&axis->lag[j])!=1 || !isfinite(axis->lag[j]) || fabs(axis->lag[j])>MAX_LAG) ok=0;
    for (int m=0;m<MICS;m++)
        if (fscanf(f,"%lf",&axis->rms[m])!=1 || !isfinite(axis->rms[m]) || axis->rms[m]<1) ok=0;
    fclose(f);
    return ok;
}

static int direction(const struct axis *obs, const struct axis *front, const struct axis *right)
{
    double aa=0,bb=0,ab=0,ax=0,bx=0,xx=0;
    for (int j=0;j<PAIRS;j++) {
        double a=front->lag[j],b=right->lag[j],x=obs->lag[j];
        aa+=a*a;bb+=b*b;ab+=a*b;ax+=a*x;bx+=b*x;xx+=x*x;
    }
    double det=aa*bb-ab*ab;
    if (aa<4 || bb<4 || det<.15*aa*bb || xx<1) return -1;
    double x=(bb*ax-ab*bx)/det, y=(aa*bx-ab*ax)/det;
    if ((ax*x+bx*y)/xx<.65 || hypot(x,y)<.45 || hypot(x,y)>1.7) return -1;
    return ((int)lround(atan2(y,x)*180/M_PI)+360)%360;
}

int main(int argc,char **argv)
{
    if (argc==3 && !strcmp(argv[1],"--calibrate")) return calibration(argv[2]);
    if (argc!=2 || strcmp(argv[1],"--direction")) {
        fprintf(stderr,"use --calibrate FILE or --direction; input is six-channel 16 kHz S16_LE\n");
        return 2;
    }
    int16_t pcm[FRAME][MICS];
    struct axis front={0},right={0};
    int calibrated=load_axis("front",&front) && load_axis("right",&right);
    if (!calibrated) {
        fprintf(stderr,"front and right calibration required\n");
        return 1;
    }
    double vx=0,vy=0;
    int angle=-1;
    int age=100;
    while (fread(pcm,sizeof(pcm),1,stdin)==1) {
        struct observation obs;
        int deg=-1;
        if (observe(pcm,&obs)) deg=direction(&obs.axis,&front,&right);
        if (deg>=0) {
            double rad=deg*M_PI/180;
            if (age>45) vx=vy=0;
            vx=.85*vx+cos(rad); vy=.85*vy+sin(rad);
            angle=((int)lround(atan2(vy,vx)*180/M_PI)+360)%360; age=0;
        } else if (age < 100) age++;
        if (deg >= 0) {
            printf("ANGLE %d\n",angle);
            fflush(stdout);
        }
    }
    return ferror(stdin)!=0;
}
