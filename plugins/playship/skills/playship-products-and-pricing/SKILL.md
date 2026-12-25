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

### The whole catalog as files

When the user keeps products in a folder, or changes several at once:

```bash
playship catalog pull --dir catalog            # subscriptions/<id>.json and products/<id>.json
# edit the files, then show the user what would change:
playship catalog push --dir catalog --dry-run
playship catalog push --dir catalog --confirm  # only after the user agrees to that list
```

`push` creates items that are not on Google Play and updates only the fields that differ. It never deletes. Changes take effect at once. In v0.24.0 and later they are sent in batches of up to 100 items of one kind, subscriptions first, so a large catalog takes a few requests; earlier versions send one request per item. If a batch fails, the batches before it stay changed, and the failed batch may have been applied in part: run `catalog push --dry-run` again and show the user what is left before retrying. Offers are not part of the catalog.

## One-time product purchase options and offers

A one-time product's purchase options (buy, rent) are part of the product: add one or change its prices with `products update`. Their state and their offers (discounts, pre-orders, game rewards) have commands of their own:

```bash
playship products purchase-options activate --product-id coins --purchase-option-id buy --confirm
playship products offers list --product-id coins
playship products offers get --product-id coins --purchase-option-id buy --offer-id launch > launch.json
playship products offers update --file launch.json --confirm
playship products offers activate --product-id coins --purchase-option-id buy --offer-id launch --confirm
```

`products offers cancel` ends a pre-order offer and cancels its pending pre-orders; it cannot be undone. `products purchase-options delete` fails while the option has offers, unless `--force` deletes them too.

## Move existing subscribers to a new price

After a base plan's price is changed, existing subscribers keep paying their old price until they are migrated:

```bash
playship subscriptions base-plans migrate-prices --product-id premium --base-plan-id monthly \
  --region US --region CA --before 2026-12-01T00:00:00Z --confirm
```

Subscribers whose price is older than `--before` are moved, and Google Play notifies them. An increase follows a notice period, and with `--increase-type opt-in` subscribers who do not accept it lose the subscription. This cannot be undone. Run it only when the user asked for this migration, for these regions, and state who is affected and how before running it.

## What cannot be undone

- **An activated base plan cannot be deleted**, only deactivated. Check the plan's price and period before activating.
- **Deleting** a subscription or product is permanent.
- **A price change reaches new buyers at once.** What happens to existing subscribers depends on the change and on Google Play's rules for price changes; do not tell the user their subscribers are unaffected. Point them to Play Console's price change documentation if they ask.
- **Deactivating** a base plan or offer stops new purchases. Existing subscribers keep theirs.

## Guardrails

- Never run a command with `--confirm` here unless the user asked for that exact change, to that product, with those values. Show the file or the diff first.
- Never invent a price. Use the user's number, and use `pricing convert` for other regions.
- Product IDs are permanent once created and are referenced by the app's code. Confirm the ID with the user before creating.
- A permission error means the account lacks "Manage store presence" for the app in Play Console or, in an app that was never published to production, "Edit and delete draft apps". Tell the user; do not look for another route.
- For a customer's order or purchase, use `playship-orders-and-purchases`.
