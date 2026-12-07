package keeper

import (
	"github.com/MANTRA-Chain/mantrachain/v8/x/sanction/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Migrator handles in-place store migrations for x/sanction.
type Migrator struct {
	keeper Keeper
}

// NewMigrator returns a new Migrator.
func NewMigrator(k Keeper) Migrator {
	return Migrator{keeper: k}
}

// InitialSanctioners are appointed as full sanctioners by Migrate1to2. They
// are mainnet's x/circuit super admins, so the same keys that can trip the
// circuit breaker can block an attacker.
var InitialSanctioners = []string{
	"mantra1qdw3trfy0ym82x239ccgrc5wxf9ujw59vvsne6",
	"mantra1s53ugc5xnsj5yjnz2qqrrlrekgtrxg8unke9ff",
	"mantra1hze5xhd5d5mwysddrutmdt7f89lztrx2xm3nk8",
	"mantra1eh6ah2sec4v8d9unt7703qe0gaqjgxx9362hsg",
	"mantra1azy7zyx7j06nae53ud5def7f5c25msfz4mglsw",
}

// Migrate1to2 sets the new params to their defaults and clears any EIP-7702
// delegation from accounts already on the blacklist. It removes any module
// account from the blacklist, since the new send restriction would stop it
// sending. Other entries are left untouched. It then appoints
// InitialSanctioners as full sanctioners, as governance would, so any of
// them on the blacklist is taken off it.
func (m Migrator) Migrate1to2(ctx sdk.Context) error {
	if err := m.keeper.Params.Set(ctx, types.DefaultParams()); err != nil {
		return err
	}
	iter, err := m.keeper.BlacklistAccounts.Iterate(ctx, nil)
	if err != nil {
		return err
	}
	addrs, err := iter.Keys()
	if err != nil {
		return err
	}
	for _, addr := range addrs {
		isModule, err := m.keeper.isModuleAccount(ctx, addr)
		if err != nil {
			return err
		}
		if isModule {
			if err := m.keeper.BlacklistAccounts.Remove(ctx, addr); err != nil {
				return err
			}
			continue
		}
		if err := m.keeper.clearCodeDelegation(ctx, addr); err != nil {
			return err
		}
	}

	sanctioners := make([]types.Sanctioner, len(InitialSanctioners))
	for i, addr := range InitialSanctioners {
		sanctioners[i] = types.Sanctioner{Address: addr, Role: types.SanctionerRole_SANCTIONER_ROLE_FULL}
	}
	if err := types.ValidateSanctioners(sanctioners); err != nil {
		return err
	}
	if err := m.keeper.AppointSanctioners(ctx, sanctioners); err != nil {
		return err
	}
	appointed, err := m.keeper.GetSanctioners(ctx)
	if err != nil {
		return err
	}
	return ctx.EventManager().EmitTypedEvent(&types.EventSanctionersUpdated{
		Sanctioners: appointed,
		Height:      ctx.BlockHeight(),
	})
}
