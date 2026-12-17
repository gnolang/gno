package keyscli

import (
	"context"
	"encoding/json"
	"flag"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	ctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/core/types"
	"github.com/gnolang/gno/tm2/pkg/commands"
	"github.com/gnolang/gno/tm2/pkg/crypto/keys/client"
)

type qCallCfg struct {
	caller string
	json   bool
}

func (c *qCallCfg) RegisterFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.caller, "caller", "", "simulated caller address (unauthenticated)")
	fs.BoolVar(&c.json, "json", false, "return Amino JSON results")
}

func newQCallCmd(root *client.BaseCfg, io commands.IO) *commands.Command {
	cfg := &qCallCfg{}
	return commands.NewCommand(commands.Metadata{
		Name:       "qcall",
		ShortUsage: "qcall [flags] <pkgpath> <func> [--] [args...]",
		ShortHelp:  "query an exported Gno function",
		LongHelp:   "Place -- before arguments that start with a dash, including negative numbers.",
	}, cfg, func(_ context.Context, args []string) error {
		if len(args) < 2 {
			return flag.ErrHelp
		}
		req := vm.QueryCallRequest{PkgPath: args[0], Func: args[1], Args: args[2:], Caller: cfg.caller}
		res, err := queryCall(root, req, cfg.json)
		if err != nil {
			return err
		}
		if res.Response.Error != nil {
			io.Printfln("Log: %s", res.Response.Log)
			return res.Response.Error
		}
		io.Println(string(res.Response.Data))
		return nil
	})
}

func queryCall(root *client.BaseCfg, req vm.QueryCallRequest, asJSON bool) (*ctypes.ResultABCIQuery, error) {
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	path := "vm/qcall"
	if asJSON {
		path = "vm/qcall_json"
	}
	return client.QueryHandler(&client.QueryCfg{RootCfg: root, Path: path, Data: string(data)})
}
