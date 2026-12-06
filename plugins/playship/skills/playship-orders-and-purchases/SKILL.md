---
name: playship-orders-and-purchases
description: Look up a customer's Google Play order or purchase with playship, list refunded and charged-back purchases, and, only on the user's explicit request, refund an order or cancel or revoke a subscription. Use when the user has an order ID (GPA...) or a purchase token and asks what was bought, whether it was paid or refunded, whether a subscription is active, wants the list of voided purchases, or asks to refund a customer or end their subscription.
---

# Orders and purchases

Looking things up is safe. **Refunding, cancelling and revoking move a customer's money or end their access, at once, and cannot be undone.** There are no MCP tools for any of this; it is CLI only.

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
- There is no dry run. `--confirm` sends it.

## Guardrails

- One request from the user covers one order or purchase. Do not refund a list because one refund was approved.
- Never choose between refund, cancel and revoke for the user. If the request is unclear, show the table above and ask.
- State the amount and what the customer loses before running anything, and report the result from the command output.
- These actions need "Manage orders and subscriptions" in Play Console. If the account lacks it, tell the user; do not look for another route.
- Order and purchase details are a customer's personal data. Show what the task needs and do not copy them elsewhere.
- Acknowledging and consuming purchases belong to the app's backend, not to this skill.
