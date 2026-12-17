package bind

import (
	"encoding/json"

	"github.com/heyxenon/xenon-core/libxenon/internal/words"
	"github.com/heyxenon/xenon-core/libxenon/providers"
	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// accountList answers with every account, signed in or not.
func (x *Xenon) accountList() (string, error) {
	listed := []providers.Status{}
	for _, a := range x.accounts {
		listed = append(listed, a.Status())
	}
	return reply(listed, nil)
}

// account is the account args names, such as {"provider":"chatgpt"}.
func (x *Xenon) account(args string) (*providers.Account, error) {
	var in struct{ Provider string }
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return nil, err
	}
	return x.accountOf(in.Provider)
}

// accountOf is the account with provider.
func (x *Xenon) accountOf(provider string) (*providers.Account, error) {
	for _, a := range x.accounts {
		if a.Provider.ID == provider {
			return a, nil
		}
	}
	return nil, &words.Word{Key: "account.unknown", Args: words.Args{"provider": provider}}
}

// thinkingAccounts gives thinking each account by provider, to call its models with.
func (x *Xenon) thinkingAccounts() map[string]thinking.Account {
	byProvider := map[string]thinking.Account{}
	for _, a := range x.accounts {
		byProvider[a.Provider.ID] = thinking.Account{API: a.Provider.API, Tokens: a}
	}
	return byProvider
}
