package thorchain

import (
	"fmt"
	"net"
	"net/url"
	"os"

	"github.com/cosmos/cosmos-sdk/client"
	ctypes "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/bech32"
	signingtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"

	// btypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	// tcTypes "gitlab.com/mayachain/thornode/bifrost/pkg/chainclients/thorchain/thorchain"
	tcTypes "gitlab.com/mayachain/thornode/x/thorchain/types"
	"github.com/gogo/protobuf/jsonpb"
	"github.com/gogo/protobuf/proto"
	"gitlab.com/mayachain/thornode/common"
	"gitlab.com/mayachain/thornode/common/cosmos"
	grpc "google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// buildUnsigned takes a MsgSend and other parameters and returns a txBuilder
// It can be used to simulateTx or as the input to signMsg before BraodcastTx
func buildUnsigned(
	txConfig client.TxConfig,
	msg *tcTypes.MsgSend,
	pubkey common.PubKey,
	memo string,
	fee ctypes.Coins,
	account uint64,
	sequence uint64,
) (client.TxBuilder, error) {
	cpk, err := cosmos.GetPubKeyFromBech32(cosmos.Bech32PubKeyTypeAccPub, pubkey.String())
	if err != nil {
		return nil, fmt.Errorf("unable to GetPubKeyFromBech32 from cosmos: %w", err)
	}
	txBuilder := txConfig.NewTxBuilder()

	err = txBuilder.SetMsgs(msg)
	if err != nil {
		return nil, fmt.Errorf("unable to SetMsgs on txBuilder: %w", err)
	}

	txBuilder.SetMemo(memo)
	txBuilder.SetFeeAmount(fee)
	txBuilder.SetGasLimit(GasLimit)

	sigData := &signingtypes.SingleSignatureData{
		SignMode: signingtypes.SignMode_SIGN_MODE_DIRECT,
	}
	sig := signingtypes.SignatureV2{
		PubKey:   cpk,
		Data:     sigData,
		Sequence: sequence,
	}

	err = txBuilder.SetSignatures(sig)
	if err != nil {
		return nil, fmt.Errorf("unable to initial SetSignatures on txBuilder: %w", err)
	}

	return txBuilder, nil
}

func fromCosmosToThorchain(c cosmos.Coin) (common.Coin, error) {
	cosmosAsset, exists := GetAssetByCosmosDenom(c.Denom)
	if !exists {
		return common.NoCoin, fmt.Errorf("asset does not exist / not whitelisted by client")
	}

	thorAsset, err := common.NewAsset(fmt.Sprintf("%s.%s", common.THORChain.String(), cosmosAsset.THORChainSymbol))
	if err != nil {
		return common.NoCoin, fmt.Errorf("invalid thorchain asset: %w", err)
	}

	return common.Coin{
		Asset:    thorAsset,
		Amount:   cosmos.NewUint(c.Amount.Uint64()),
		Decimals: int64(cosmosAsset.CosmosDecimals),
	}, nil
}

func fromThorchainToCosmos(coin common.Coin) (cosmos.Coin, error) {
	asset, exists := GetAssetByThorchainSymbol(coin.Asset.Symbol.String())
	if !exists {
		return cosmos.Coin{}, fmt.Errorf("asset does not exist / not whitelisted by client")
	}

	amount := coin.Amount.BigInt()
	return cosmos.NewCoin(asset.CosmosDenom, ctypes.NewIntFromBigInt(amount)), nil
}

// Bifrost only supports an "RPCHost" in its configuration.
// We also need to access GRPC for Cosmos chains
func getGRPCConn(host string) (*grpc.ClientConn, error) {
	url, err := url.Parse(host)
	if err != nil {
		return &grpc.ClientConn{}, fmt.Errorf("unable to parse RPCHost,err: %w", err)
	}
	host, _, _ = net.SplitHostPort(url.Host)
	// CHANGEME: all Cosmos GRPC should be on port 9090. Update this if your chain uses something use else.
	grpcHost := fmt.Sprintf("%s:9090", host)

	return grpc.Dial(grpcHost, grpc.WithTransportCredentials(insecure.NewCredentials()))
}

func unmarshalJSONToPb(filePath string, msg proto.Message) error {
	jsonFile, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer jsonFile.Close()

	u := new(jsonpb.Unmarshaler)
	u.AllowUnknownFields = true
	return u.Unmarshal(jsonFile, msg)
}

// TODO Consider implement optimized solution
// github.com/cosmos/cosmos-sdk/pull/8717
// github.com/cosmos/cosmos-sdk/pull/8694
func accAddressToString(acc ctypes.AccAddress, prefix string) (string, error) {
  if acc.Empty() {
    return "", fmt.Errorf("empty account address")
  }

  bech32Addr, err := bech32.ConvertAndEncode(prefix, acc)
  if err != nil {
    return "", fmt.Errorf("unable to encode AccAddress to bech32: %w", err)
  }

  return bech32Addr, nil
}
