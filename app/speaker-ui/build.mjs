// SPDX-License-Identifier: GPL-2.0-only
import { compile } from '@vue/compiler-dom'
import { build } from 'esbuild'
import { copyFile, mkdir, readFile, writeFile } from 'node:fs/promises'
import { gzipSync } from 'node:zlib'

await mkdir('dist', { recursive:true })
const panel=await readFile('panel.html','utf8')
await build({
  entryPoints: ['app.js', 'style.css'], outdir: 'dist', bundle: true, minify: true,
  target: 'es2020', charset:'utf8', legalComments: 'none',
  define: {
    'process.env.NODE_ENV': '"production"', __VUE_OPTIONS_API__: 'false',
    __VUE_PROD_DEVTOOLS__: 'false', __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: 'false',
  },
  plugins: [{ name: 'precompiled-vue', setup(builder) {
    builder.onLoad({ filter: /\.html$/ }, async ({path}) => {
      let source = await readFile(path, 'utf8')
      if (!/\/(remote|voice)\.html$/.test(path)) source = panel.replace('<!--content-->',()=>source)
      const {code} = compile(source, {mode:'module', hoistStatic:true, cacheHandlers:true})
      return {contents:code,loader:'js'}
    })
  } }],
})
for (const name of ['index.html', 'speaker.svg']) await copyFile(name, 'dist/'+name)
await copyFile('node_modules/vue/LICENSE', 'dist/LICENSE.vue')
let bytes = 0, packed = 0
for (const name of ['index.html', 'app.js', 'style.css', 'speaker.svg']) {
  const data = await readFile('dist/'+name)
  bytes += data.length
  if (/\.(js|css)$/.test(name)) {
    const compressed = gzipSync(data,{level:9})
    packed += compressed.length
    await writeFile('dist/'+name+'.gz',compressed)
  } else packed += data.length
}
console.log('Vue UI '+bytes+' B, installed '+packed+' B')
if (packed > 96*1024) throw Error('UI exceeds S1 service bundle limit')
