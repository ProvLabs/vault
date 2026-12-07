## [v1.3.0](https://github.com/provlabs/vault/releases/tag/v1.3.0) 2026-12-07

This release bumps the module `ConsensusVersion` to 4 and requires a
coordinated upgrade. The v3->v4 migration does three things: it normalizes the
new `interest_remainder` and `fee_remainder` fields on every vault to an
explicit zero, it seeds the new `max_aum_fee_bips` param at 100 bps (or at
`default_aum_fee_bips` if that is higher) without changing any vault's rate,
and it halts accrual on every paused vault by zeroing its current interest
rate and accrual periods and removing its reconciliation queue entries while
keeping the desired rate. A vault the remainder normalization cannot persist
is logged and skipped rather than failing the upgrade.

Interest and AUM fee accrual now carry their sub-unit fraction across
reconciliation periods instead of truncating it, so settled totals no longer
depend on how often a vault reconciles. This is API breaking for Go callers:
`interest.CalculateInterestEarned` and `interest.CalculateAUMFee` are replaced
by `CalculateInterestEarnedDec` and `CalculateAUMFeeDec`, and
`Keeper.CalculateAccruedAUMFeePayment` is removed.

Two limits are new. A per-vault `max_total_value` cap, set with
`MsgUpdateMaxTotalValue`, rejects any swap-in that would push net total vault
value past it; `EstimateSwapIn` does not apply the cap. The governance-set
`max_aum_fee_bips` param caps the rate the tech fee address can set with
`UpdateVaultAUMFeeBips`.

`CreateVault` can now adopt a share marker created in advance in the
`Proposed` status, so a proposer can hold a share denom through a vault
creation proposal's voting period, and it adopts an unused base or vesting
account at the vault address instead of failing.

The rest of the release is a hardening pass over paused-vault accounting,
payout scheduling, swap limit parsing, bridged share capacity, and genesis
validation.

### Features

* Let `CreateVault` adopt a share marker created in advance in the `Proposed` status with deposit access required when the signer holds admin access on it, so a proposer can hold a share denom through a vault creation proposal's voting period [PR 275](https://github.com/provlabs/vault/pull/275).
* Added a per-vault `max_total_value` cap, set with `MsgUpdateMaxTotalValue`, that rejects any swap-in that would push net total vault value past it; `EstimateSwapIn` does not apply the cap, and value estimates now cap negative interest at what reconciliation can reclaim [PR 275](https://github.com/provlabs/vault/pull/275).
* Registered a `paused-accrual` invariant asserting that no paused vault carries a live current interest rate or an open interest or fee accrual period [PR 275](https://github.com/provlabs/vault/pull/275).

### Improvements

* Pin that tightening the interest rate bounds past the rate in force is rejected, and document that the bounds are unset by default [PR 275](https://github.com/provlabs/vault/pull/275).
* Document that deduplicating remote bridge events is the bridge operator's job [PR 275](https://github.com/provlabs/vault/pull/275).
* Correct the spec and godocs on NAV write paths, the v1→v2 AUM fee fallback, and interest accrual on gross TVV [PR 275](https://github.com/provlabs/vault/pull/275).
* Add `forfeited_amount` to `EventVaultFeeCollected`, recording AUM fee liability dropped by the gross-value cap [PR 275](https://github.com/provlabs/vault/pull/275).
* Add a TypeScript example under contrib/examples showing how to query vault pricing via the Query/Vault REST endpoint [#272](https://github.com/provlabs/vault/issues/272), [PR 273](https://github.com/provlabs/vault/pull/273).
* Recommend an `x/group` policy address as the vault admin, since the admin cannot be changed after creation [PR 275](https://github.com/provlabs/vault/pull/275).

### Bug Fixes

* Reject a genesis pending swap-out queue with duplicate ids, a latest sequence number that does not exceed every id, or a redeem denom other than the vault underlying asset, at validation time instead of as an InitGenesis panic or a later swap-out failure [PR 275](https://github.com/provlabs/vault/pull/275).
* Forecast payout timeout interest affordability over the window `PerformVaultInterestTransfer` applies, so a block landing after the timeout cannot pass the forecast and then fail the transfer [PR 275](https://github.com/provlabs/vault/pull/275).
* Reject a vault `period_timeout` or `fee_period_timeout` of exactly `math.MinInt64`, the one negative value `VaultAccount.Validate` still accepted, and check a genesis timeout-queue time against the int64 bound before comparing it to the vault so an oversized entry is reported as such [PR 275](https://github.com/provlabs/vault/pull/275).
* Parse `EstimateSwapOut` shares and swap-limit strings as base-10 only, rejecting hex, octal, binary, and underscore literals [PR 275](https://github.com/provlabs/vault/pull/275).
* Adopt an unused base or vesting account at the vault address in `CreateVault` instead of failing on bank-send or vesting-account squatting [PR 275](https://github.com/provlabs/vault/pull/275).
* Enforce swap limits as base-10 and store them in canonical form, so a leading-zero limit such as `"0100"` is no longer read as octal [PR 275](https://github.com/provlabs/vault/pull/275).
* Reject a swap-in that would raise `total_shares` past the x/marker `max_supply`, so new deposits cannot consume the mint capacity bridged-out shares need to return [PR 275](https://github.com/provlabs/vault/pull/275).
* Report a paused vault's frozen `PausedBalance` unchanged from the `Vault` query instead of subtracting `OutstandingAumFee` a second time or projecting interest onto it [PR 275](https://github.com/provlabs/vault/pull/275).
* Republish the marker mirrored share NAV when a paused vault resumes through `UnpauseVault` or `RepriceVault` with `resume`, so a vault with no interest and no AUM fee no longer keeps the pre-reprice price on its share marker. A failed publication is logged without failing the resume, and a missing share marker now returns an error instead of a nil dereference [PR 275](https://github.com/provlabs/vault/pull/275).
* Preserve `PeriodStart` when a payable vault is promoted out of the `PayoutVerificationSet`, so a promotion that lands in a later block than the one that started the period no longer drops the interest accrued in between [PR 275](https://github.com/provlabs/vault/pull/275).
* Forecast interest affordability at promotion over the period already accrued plus the 24 hour window, so a vault promoted out of the `PayoutVerificationSet` well after its period started is checked for the whole interval its next payout timeout settles [PR 275](https://github.com/provlabs/vault/pull/275).

### Api Breaking

* Replaced `interest.CalculateInterestEarned` and `interest.CalculateAUMFee` with `CalculateInterestEarnedDec` and `CalculateAUMFeeDec`, which return the untruncated `sdkmath.LegacyDec` accrual for callers to fold with `interest.FoldRemainder`, and removed `Keeper.CalculateAccruedAUMFeePayment` [PR 275](https://github.com/provlabs/vault/pull/275).

### State Machine Breaking

* Carry the sub-unit fraction of interest settlements and AUM fee collections across reconciliation periods in the new `interest_remainder` and `fee_remainder` fields on `VaultAccount`, folding the stored fraction into each accrual before truncation so no sub-unit yield or protocol revenue is discarded at settlement or collection. Bumped the module consensus version to 4 with a v3->v4 migration that normalizes the legacy empty remainder fields to an explicit zero; a vault the normalization cannot persist is logged and skipped rather than failing the upgrade [PR 275](https://github.com/provlabs/vault/pull/275).
* `CreateVault` adopts deposit-protected `Proposed` share markers the signer administers and unused base or vesting accounts at the vault address, and moves balances already at the share marker address into the vault account [PR 275](https://github.com/provlabs/vault/pull/275).
* Swap limits stored with a leading zero are now enforced at their base-10 value instead of octal (except a stored pair the v3->v4 migration keeps at its octal values because base-10 would put the minimum above the maximum), and the swap-limit setters and `CreateVault` store limits in canonical base-10 form [PR 275](https://github.com/provlabs/vault/pull/275).
* The v3->v4 migration now rewrites every stored swap limit that is not a plain decimal literal (a hexadecimal, binary, `0o` octal, or underscore-separated value accepted by earlier releases) in canonical base-10 at the value it was enforced with, so the vault still passes validation on its next write. A stored minimum and maximum pair that the base-10 reading of a leading-zero limit would invert (such as a minimum of `"0100"` with a maximum of `"70"`) is rewritten at the octal value it was enforced with instead; a vault the rewrite cannot persist is logged and skipped rather than failing the upgrade [PR 275](https://github.com/provlabs/vault/pull/275).
* `UpdateInterestRate` on a paused vault now records only the desired rate, leaving the current rate at zero and the vault out of the `PayoutVerificationSet` until it is unpaused [PR 275](https://github.com/provlabs/vault/pull/275).
* The v3->v4 migration now halts accrual on every paused vault, zeroing its current interest rate and accrual periods and removing its reconciliation queue entries while keeping the desired rate, and `UpdateInterestRate` on a paused vault does the same [PR 275](https://github.com/provlabs/vault/pull/275).
* Promoting a payable vault out of the `PayoutVerificationSet` now keeps its `PeriodStart` instead of resetting it to the block time, so a promotion that lands in a later block than the one that started the period writes different vault state than earlier versions and requires a coordinated upgrade [PR 275](https://github.com/provlabs/vault/pull/275).
* A vault promoted out of the `PayoutVerificationSet` in a later block than the one that started its period must now afford the accrued seconds as well as the 24 hour forecast, so a vault that earlier versions promoted can instead have its current rate zeroed [PR 275](https://github.com/provlabs/vault/pull/275).
* Added the governance-set `max_aum_fee_bips` module param (default 100 bps), which caps the rate the tech fee address can set with `UpdateVaultAUMFeeBips` and the `default_aum_fee_bips` param. A vault already above a lowered cap keeps its rate until the tech fee address lowers it. The v3->v4 migration seeds the param at 100 bps, or at `default_aum_fee_bips` if that is higher, and changes no vault rates [PR 275](https://github.com/provlabs/vault/pull/275).

### Full Commit History

* https://github.com/provlabs/vault/compare/v1.2.4...v1.3.0

