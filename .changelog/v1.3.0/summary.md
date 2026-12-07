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
