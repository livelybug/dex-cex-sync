// [DEBUG-cloop] THE feedback loop for the reported bug.
// Drives the real UI at localhost:5173 with /api/price-history stubbed to captured
// fixtures (deterministic replay), clicks tabs, and asserts the user-perceived
// symptom: "Chain Price line displays as zero" == Y-axis floors to ~0 while the
// data minimum is 8031 (line merges visually with the zero baseline).
// RED on V2 tab, GREEN on V3 tab (the tabs the user says are fine).
import puppeteer from 'puppeteer-core'
import { readFileSync } from 'node:fs'

const CHROME = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const UI = 'http://localhost:5173'
const fixture = (f) => readFileSync(new URL(`./${f}`, import.meta.url), 'utf8')

const browser = await puppeteer.launch({ executablePath: CHROME, headless: true })
try {
  const page = await browser.newPage()
  await page.setViewport({ width: 1280, height: 900 })
  page.on('pageerror', (e) => console.log('  [pageerror]', e.message))

  await page.setRequestInterception(true)
  page.on('request', (req) => {
    const url = req.url()
    if (url.includes('/api/price-history')) {
      const pool = new URL(url).searchParams.get('pool')
      const body = fixture(`fixture-${pool}.json`)
      return req.respond({ contentType: 'application/json', headers: { 'Access-Control-Allow-Origin': '*' }, body })
    }
    return req.continue()
  })

  await page.goto(UI, { waitUntil: 'networkidle2', timeout: 20000 })

  const measure = async (label) => {
    await page.waitForFunction(
      () =>
        document.querySelector('svg path[name="Chain Price"]') &&
        document.querySelector('svg path[name="Binance Price"]'),
      { timeout: 10000 },
    )
    await new Promise((r) => setTimeout(r, 1800)) // let line animation settle
    return page.evaluate(() => {
      const ticks = [...document.querySelectorAll('.recharts-yAxis-tick-labels text')].map((t) =>
        parseFloat(t.textContent.replace(/,/g, '')),
      ).filter((n) => !Number.isNaN(n))
      return { ticks }
    }).then(async ({ ticks }) => {
      const data = JSON.parse(fixture(label.includes('V2') ? 'fixture-v2.json' : 'fixture-v3.json'))
      const dataMin = Math.min(...data.map((p) => Math.min(p.chain_price, p.binance_price)))
      const axisMin = Math.min(...ticks)
      const ratio = axisMin / dataMin // ~1 = tight axis (good); ~0 = axis floored to zero (bug)
      const bad = ratio < 0.5
      console.log(`${label}: Y-axis ticks [${ticks.join(', ')}]  dataMin=${dataMin}`)
      console.log(`  axisMin/dataMin = ${ratio.toFixed(2)} -> ${bad ? 'RED (chain line reads as zero)' : 'GREEN'}`)
      return bad
    })
  }

  const clickTab = async (label) => {
    await page.evaluate((txt) => {
      ;[...document.querySelectorAll('button')].find((b) => b.textContent.trim() === txt)?.click()
    }, label)
  }

  const results = []
  await clickTab('V2 BTC-USDT')
  await new Promise((r) => setTimeout(r, 500))
  results.push(['V2', await measure('V2 BTC-USDT')])
  for (const tab of ['V3 BTC-USDT', 'V4 BTC-USDT']) {
    await clickTab(tab)
    await new Promise((r) => setTimeout(r, 2500)) // chart swap + animation
    results.push([tab.split(' ')[0], await measure(tab)])
  }

  const bad = results.filter(([, b]) => b)
  console.log(bad.length ? `LOOP: RED — axis floors to zero on: ${bad.map(([t]) => t).join(', ')}` : 'LOOP: GREEN — no tab floors its Y-axis to zero')
  process.exit(bad.length ? 1 : 0)
} finally {
  await browser.close()
}
