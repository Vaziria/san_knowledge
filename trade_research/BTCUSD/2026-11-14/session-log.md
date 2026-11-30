# BTCUSD trading session log — 2026-11-14

- Session date: 2026-11-14 (WIB, UTC+7)
- Scope: market-hours discussion, CFDs, BTC market check, and a conditional BTC setup.
- Execution: analysis only. No orders were placed.

## Discussion and agreed rule

- San confirmed rule #1: every trade idea must include both a stop-loss and a take-profit. If either cannot be grounded, do not give an actionable setup.
- A CFD (contract for difference) is a broker contract based on price changes; the trader does not own the underlying BTC. A CFD can be long (buy) or short (sell); leverage magnifies losses as well as gains.[4][5]
- BTC spot trades through weekends; Exness lists crypto CFD trading as 24/7 except during server maintenance.[2][3]
- Exness listed XAU trading hours as Sunday 22:05–Friday 20:58 GMT. At 23:43 WIB on Saturday, Nov 14, gold was closed; the listed schedule converts to a next opening Monday, Nov 16, at 05:05 WIB.[1]

## BTC market data captured

Reference venue: Kraken XBT/USD spot, not Exness BTCUSD CFD. Data was fetched around 16:50 UTC (23:50 WIB); broker pricing and spreads may differ.[6][7]

- Latest ticker: $65,076.50; bid $65,076.40, ask $65,076.50.
- 24-hour open: $68,237.40; high: $68,369.70; low: $65,007.00.
- The hourly candle beginning 16:00 UTC was still forming at retrieval: open $65,686.90, high $65,698.40, low $64,999.10, latest reported close/value $65,115.40. Do not treat that value as a completed hourly close.[7]
- A market report earlier in the day cited $65,760 as the day's low and $64,116 as the Aug. 19 low; the later Kraken ticker/candle data shows price subsequently fell below $65,760. The $64,116 level is a prior reference, not a guaranteed support or target.[8]

## News/context

At 14:55 UTC, the report said no Saturday data release or central-bank event was scheduled and it had no verified trigger for the selloff. It noted thin weekend liquidity and elevated risk of sharp moves.[8]

## Conditional idea discussed (not advice)

- Direction: short, only after a bounce and rejection.
- Entry area: $65,600–$65,760 after rejection/confirmation; do not chase price near the $65,000 area.
- Stop-loss: $66,402.
- Take-profit: $64,116, the prior low cited by the report.[8]
- Reason: bearish intraday price action; the proposed entry waits for a retest of the broken $65,760 area. The stop is above the earlier $66,402 low cited in the report.[8]
- Risk: high, especially in thin weekend conditions. Stop distance is about 1.0–1.2% of entry before spread/slippage; leverage can increase account-level losses.[4][8]
- Status: not triggered. The market was below the proposed entry area at the captured quote. Recheck live Exness CFD pricing, spread, and candles before considering it.

## Data/tool caveat

The local `san_exness` CLI is read-only and no Exness API credentials were configured in this session, so the quoted price and candles came from Kraken spot rather than the Exness account.

## Sources

[1] https://www.exness.com/commodities — Exness commodity trading hours
[2] https://help.coinbase.com/en/other-topics/stocks-vs-crypto — Coinbase: stocks vs. crypto trading hours
[3] https://www.exness.com/crypto — Exness crypto CFD trading hours
[4] https://www.exness.com/crypto/btcusd — Exness BTCUSD leverage and risk
[5] https://my.exness.com/cdn/media/exnesssc/exness_sc_client_agreement.pdf — Exness client agreement: long and short positions
[6] https://api.kraken.com/0/public/Ticker?pair=XBTUSD — Kraken XBT/USD live ticker
[7] https://api.kraken.com/0/public/OHLC?pair=XBTUSD&interval=60&since=1794614400 — Kraken XBT/USD hourly candles Nov 14 2026
[8] https://cryptowatchdesk.com/news/market-read-14-nov-bitcoin-65760-lowest-since-19-august-thin-saturday-trade-ether-1837 — Crypto Watch Desk BTC market read, Nov 14
