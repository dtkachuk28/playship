---
name: playship-orders-and-purchases
description: Look up a customer's Google Play order or purchase with playship, list refunded and charged-back purchases, and, only on the user's explicit request, refund an order, cancel or revoke a subscription, defer its renewal, schedule a change of plan, acknowledge or consume a purchase, answer a chargeback review, or report a payment made outside Google Play billing (an external transaction) or its refund. Use when the user has an order ID (GPA...) or a purchase token and asks what was bought, whether it was paid or refunded, whether a subscription is active, wants the list of voided purchases, or asks to refund a customer, end or extend their subscription, fix an unacknowledged purchase, respond to a chargeback, or report alternative billing or external offer payments.
---

# Orders and purchases

Looking things up is safe. **Everything else here changes a customer's purchase at once: it moves their money, ends or extends their access, or settles a dispute. Most of it cannot be undone.** There are no MCP tools for any of this; it is CLI only.

## What identifies a purchase

- **Order ID**: the `GPA.1234-5678-9012-34567` number on the customer's receipt. Use it with `orders`.
- **Purchase token**: the long string the Play Billing Library gives the app. Use it with `purchases`. `orders get` shows it as `purchaseToken`. Every command that takes `--token` also takes `--token-file <file>` (or `--token-file -` for standard input), which keeps the token out of the process list and shell history; prefer it in scripts and CI.

## Look up

```bash
playship orders get --order-id GPA.1234-5678-9012-34567
playship purchases subscriptions get --token <purchase token>
playship purchases products get --token <purchase token>
```

An order shows what was bought, the amounts, the state and its history. A subscription purchase shows whether it is active, when the paid period ends and whether it renews.

Purchases that were refunded, cancelled or charged back, by the customer, by the developer or by Google:

```bash
playship purchases voided --paginate
playship purchases voided --subscriptions --since 2026-11-20T00:00:00Z
```

Google keeps 30 days of them, which is also the default window. Without `--subscriptions`, only one-time product purchases are listed. Use the list to take away what was bought in the app's own backend.

## When a lookup fails

| Message | Meaning |
| --- | --- |
| "The following order(s) were not found" | The app has no order with that ID. Check the ID and the package; this is not a permission problem. With several `--order-id` flags, one unknown ID fails the whole request. |
| "Invalid Value" on a purchase token | Google Play does not recognise the token, for example because it was cut short when copied. |
| "Insufficient permissions" | The account needs "View financial data" in Play Console. After it is granted, Google Play can go on refusing for a few minutes. |

## Refund, cancel, revoke

Do none of these unless the user asked for that action on that order or purchase. Look the purchase up first and show the user what it is: the product, the amount, the date and the state.

| The user wants | Command | Effect |
| --- | --- | --- |
| Money back, customer keeps the item | `orders refund` | Full refund of the order |
| Money back and access ended | `orders refund` with `--revoke` | Full refund; access ends at once, a subscription's future payments stop |
| No more renewals, access until the paid period ends | `purchases subscriptions cancel` | No refund |
| Subscription ended now, with a refund | `purchases subscriptions revoke` | Access ends at once; `--refund full` or `--refund prorated` |

```bash
playship orders refund --order-id GPA.1234-5678-9012-34567 --confirm
playship purchases subscriptions cancel --token <purchase token> --type USER_REQUESTED_STOP_RENEWALS --confirm
playship purchases subscriptions revoke --token <purchase token> --refund prorated --confirm
```

- `cancel --type` says who asked, in Google's terms: `USER_REQUESTED_STOP_RENEWALS` when the customer asked (the subscription can be restored), `DEVELOPER_REQUESTED_STOP_PAYMENTS` when the developer decided (it cannot).
- Orders older than three years cannot be refunded.
- In v0.24.0 and later, `cancel` and `revoke` take an optional `--etag`: the subscription's `etag` from `purchases subscriptions get`. Google Play then acts only if the subscription is still in the state that was shown to the user, and refuses if it changed since. Use it when time passed between the lookup and the user's go-ahead. On a refusal, look the subscription up again and show the user its new state; do not retry with the new etag on your own.
- There is no dry run. `--confirm` sends it.

## Defer a renewal, change a plan

The commands in this section and the two after it need playship v0.21.0 or later. If one is reported as an unknown command, check `playship version` and tell the user to update.

| The user wants | Command | Effect |
| --- | --- | --- |
| Give a subscriber extra time | `purchases subscriptions defer` | Every item expires, and is next charged, later by `--by`; access continues meanwhile |
| Move a subscriber to another plan at a renewal | `purchases subscriptions plan-transition schedule` | Takes place at the renewal on or after `--not-before` |
| Take a scheduled move back | `purchases subscriptions plan-transition cancel` | Only a transition scheduled with `--mode tentative` can be cancelled |
| Turn a discounted offer's targeting on or off for one subscriber | `purchases subscriptions offer-targeting activate` or `deactivate` | Takes `--offer-id` |

```bash
playship purchases subscriptions get --token <purchase token>          # read the etag
playship purchases subscriptions defer --token <purchase token> --by 7d --etag <etag> --dry-run
playship purchases subscriptions defer --token <purchase token> --by 7d --etag <etag> --confirm
playship purchases subscriptions plan-transition schedule --token <purchase token> --product-id premium --not-before 2027-01-15T00:00:00Z --mode tentative --confirm
```

- `defer` is the one command here with a dry run: with `--dry-run` Google Play checks the deferral and answers with the new expiry times without changing anything. Run it first and show the user the result.
- `--etag` is the subscription's `etag` from `purchases subscriptions get`. `defer` requires it; Google Play refuses if the subscription changed since it was read. Read it again and retry; do not loop.
- `--mode definite` schedules a plan transition that cannot be cancelled. Never choose it for the user.

## Acknowledge or consume by hand

The app's backend acknowledges and consumes purchases. These commands settle one purchase the backend missed:

```bash
playship purchases products acknowledge --product-id coins_100 --token <purchase token> --confirm
playship purchases products consume --product-id coins_100 --token <purchase token> --confirm
playship purchases subscriptions acknowledge --product-id premium --token <purchase token> --confirm
```

- Google Play refunds a purchase that is not acknowledged within three days. Look the purchase up first; acknowledge only if it is still unacknowledged and the customer did get what they bought.
- Consuming lets the customer buy the product again. Whether they keep what it gave them is up to the app.
- Neither can be undone, and neither is a fix for a backend that keeps missing purchases: say so, and leave the backend to the user.

## Answer a chargeback review

When Google Play notifies the developer of a pending refund review for a chargeback, `orders review-refund` sends the developer's side: a preference (`approve`, `decline` or `neutral`), whether the customer had a sample or trial before buying, and optionally how much of the purchase they used.

```bash
playship orders review-refund --order-id GPA.1234-5678-9012-34567 --pending-refund-token-file token.txt --preference decline --sample-provided --consumed-percent 45.2 --confirm
```

- The pending refund token comes from Google Play's notification. If the user does not have it, the command cannot be run; do not guess one.
- Every answer is the user's: the preference, `--sample-provided` or `--sample-provided=false`, and the usage figures. Ask for each; never fill one in.
- Google Play makes the decision. The command only states a preference.

## Report a payment made outside Google Play's billing

For apps enrolled in alternative billing, user choice billing or external offers (playship v0.27.0 or later). Each payment made that way has to be reported to Google, which charges its service fee on it. The app's backend normally does this; these commands are for one payment it missed.

```bash
playship external-transactions get --transaction-id order-1001
playship external-transactions create --transaction-id order-1001 --pre-tax-amount 4.99 --tax-amount 0.45 --currency USD --region US --transaction-time 2026-12-20T15:04:05Z --token-file token.txt --confirm
playship external-transactions refund --transaction-id order-1001 --full --refund-time 2026-12-21T09:30:00Z --confirm
```

- **There is no dry run, and a report cannot be edited or deleted**, only refunded. Show the user the ID, both amounts, the currency, the region and the time, and get agreement to exactly those before `--confirm`. Every value is the user's: never work out a tax amount, a region or a time for them.
- `--transaction-id` is the developer's own ID, unique in the app, with nothing personal in it.
- The first payment needs the token from the Play Billing Library. A later payment of a subscription has `--initial-transaction-id` and `--subscription` instead of a token.
- External offers, app downloads and partner programs need `--file` with Google's ExternalTransaction JSON.
- `refund` only tells Google about a refund. It sends the customer nothing. A partial refund has `--pre-tax-amount`, `--currency` and a `--refund-id` of its own.
- If the error says that Google Play may have recorded it, run `get` with the same ID before anything else. Never send it again under a new ID: that would report the payment twice.

## Guardrails

- One request from the user covers one order or purchase. Do not refund a list because one refund was approved.
- Never choose between refund, cancel, revoke and defer for the user. If the request is unclear, show the tables above and ask.
- State the amount and what the customer loses before running anything, and report the result from the command output.
- These actions need "Manage orders and subscriptions" in Play Console. If the account lacks it, tell the user; do not look for another route.
- Order and purchase details are a customer's personal data. Show what the task needs and do not copy them elsewhere.
