---
name: playship-products-and-pricing
description: Read and change what an Android app sells on Google Play with playship - subscriptions, base plans, offers and one-time products, and convert a price into every region's price. Use when the user asks what subscriptions or in-app products the app has, what they cost in a country, wants to add or change a subscription, base plan, offer or in-app product, change a price, or activate or stop selling a plan.
---

# Products and prices

Reading is safe. **Every change here takes effect at once**: products are not part of an edit, so there is no dry run, and a change alters what users can buy and at what price. Read first, show the user the exact change, and run it only after they agree to it.

MCP tools, all read only: `subscriptions_list`, `subscriptions_get`, `subscriptions_offers`, `products_list`, `products_get`, `pricing_convert`. Changes are CLI only.

## Read

```bash
playship subscriptions list --paginate
playship subscriptions get --product-id premium
playship subscriptions offers --product-id premium --base-plan-id monthly
playship products list
playship products get --product-id coins
```

A subscription has listings (its name and benefits per language) and base plans. A base plan has a billing period and a price per region, and can carry offers such as a free trial. A one-time product has purchase options with a price per region. The output is Google's own JSON, so the [API reference](https://developers.google.com/android-publisher/api-ref/rest) describes every field.

## Work out prices

```bash
playship pricing convert --price 4.99 --currency USD --output table
```

Google Play answers with the price for every region at today's exchange rates, following each country's pricing patterns. The price given is before tax. Nothing is changed. The answer has the shape that regional prices take in a base plan or purchase option, and it names the current regions version.

## Change something

The safe way is to save what is there, edit the file, show the difference, and send it back:

```bash
playship subscriptions get --product-id premium > premium.json
# edit premium.json, then show the user the diff
playship subscriptions update --product-id premium --file premium.json --confirm
```

The same pattern works for `playship products update` and `playship subscriptions offers update`. An update writes the fields that are in the file and leaves the others alone; `--update-mask` names the fields when that is not what is wanted. Read `--help` for the command before using it.

Creating:

```bash
playship subscriptions create --file premium.json --confirm
playship products create --file coins.json --confirm
```

Base plans and offers start as drafts. They can be bought only once activated:

```bash
playship subscriptions base-plans activate --product-id premium --base-plan-id monthly --confirm
playship subscriptions base-plans deactivate --product-id premium --base-plan-id monthly --confirm
```

## What cannot be undone

- **An activated base plan cannot be deleted**, only deactivated. Check the plan's price and period before activating.
- **Deleting** a subscription or product is permanent.
- **A price change reaches new buyers at once.** What happens to existing subscribers depends on the change and on Google Play's rules for price changes; do not tell the user their subscribers are unaffected. Point them to Play Console's price change documentation if they ask.
- **Deactivating** a base plan or offer stops new purchases. Existing subscribers keep theirs.

## Guardrails

- Never run a command with `--confirm` here unless the user asked for that exact change, to that product, with those values. Show the file or the diff first.
- Never invent a price. Use the user's number, and use `pricing convert` for other regions.
- Product IDs are permanent once created and are referenced by the app's code. Confirm the ID with the user before creating.
- A permission error means the account lacks the permission to manage products in Play Console. Tell the user; do not look for another route.
- For a customer's order or purchase, use `playship-orders-and-purchases`.
