package miner

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"
)

// Block is one mined block, identified by its height and hash.
type Block struct {
	Height int64
	Hash   string
}

// BlockGenerator mines one block and returns it. RPCClient is the production implementation,
// talking to btcd's JSON-RPC.
type BlockGenerator interface {
	Generate(ctx context.Context) (Block, error)
}

// RPCClient calls btcd's JSON-RPC 1.0 endpoint over HTTPS, trusting only the configured CA/cert.
type RPCClient struct {
	url  string
	user string
	pass string
	http *http.Client
}

// NewRPCClient reads the configured cert file and builds a client that only trusts that
// certificate (TLS verification stays on; a server with another certificate is rejected). It does
// not dial btcd yet.
func NewRPCClient(cfg Config) (*RPCClient, error) {
	certPEM, err := os.ReadFile(cfg.RPCCert)
	if err != nil {
		return nil, fmt.Errorf("reading btcd RPC cert %s: %w", cfg.RPCCert, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		return nil, fmt.Errorf("btcd RPC cert %s contains no usable certificate", cfg.RPCCert)
	}

	return &RPCClient{
		url:  cfg.RPCURL,
		user: cfg.RPCUser,
		pass: cfg.RPCPass,
		http: &http.Client{
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}},
			Timeout:   30 * time.Second,
		},
	}, nil
}

// jsonRPCRequest is a JSON-RPC 1.0 request, as btcd expects it.
type jsonRPCRequest struct {
	Jsonrpc string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
}

// jsonRPCResponse is a JSON-RPC 1.0 response. Error is decoded but its message is never surfaced
// in a returned error, so that a password accidentally echoed by the server cannot leak.
type jsonRPCResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *jsonRPCError   `json:"error"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// call sends one JSON-RPC request and decodes its result into out (when out is not nil). It never
// includes the RPC password or the server's raw error message in the returned error.
func (c *RPCClient) call(ctx context.Context, method string, params []any, out any) error {
	body, err := json.Marshal(jsonRPCRequest{Jsonrpc: "1.0", ID: 1, Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("encoding %s request: %w", method, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building %s request: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(c.user, c.pass)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("calling btcd %s: %w", method, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("btcd %s: unexpected HTTP status %s", method, resp.Status)
	}

	var rpcResp jsonRPCResponse
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return fmt.Errorf("decoding btcd %s response: %w", method, err)
	}
	if rpcResp.Error != nil {
		return fmt.Errorf("btcd %s returned rpc error %d", method, rpcResp.Error.Code)
	}
	if out != nil {
		if err := json.Unmarshal(rpcResp.Result, out); err != nil {
			return fmt.Errorf("decoding btcd %s result: %w", method, err)
		}
	}
	return nil
}

// BlockCount returns the height of the chain (`getblockcount`).
func (c *RPCClient) BlockCount(ctx context.Context) (int64, error) {
	var height int64
	// btcd rejects a request without a params array
	if err := c.call(ctx, "getblockcount", []any{}, &height); err != nil {
		return 0, err
	}
	return height, nil
}

// GenerateBlocks mines count blocks (`generate [count]`).
func (c *RPCClient) GenerateBlocks(ctx context.Context, count int64) error {
	var hashes []string
	if err := c.call(ctx, "generate", []any{count}, &hashes); err != nil {
		return err
	}
	if int64(len(hashes)) != count {
		return fmt.Errorf("btcd generate returned %d block hashes instead of %d", len(hashes), count)
	}
	return nil
}

// blockHeader is the subset of `getblockheader`'s verbose result the miner needs.
type blockHeader struct {
	Hash   string `json:"hash"`
	Height int64  `json:"height"`
}

// Generate mines exactly one block (`generate [1]`), then reads back the height of that exact
// hash with `getblockheader [hash, true]`. Reading the header of the hash it just mined, rather
// than trusting a count or the chain tip, avoids a race with someone mining by hand.
func (c *RPCClient) Generate(ctx context.Context) (Block, error) {
	var hashes []string
	if err := c.call(ctx, "generate", []any{1}, &hashes); err != nil {
		return Block{}, err
	}
	if len(hashes) == 0 {
		return Block{}, fmt.Errorf("btcd generate returned no block hash")
	}
	hash := hashes[0]

	var header blockHeader
	if err := c.call(ctx, "getblockheader", []any{hash, true}, &header); err != nil {
		return Block{}, err
	}

	return Block{Height: header.Height, Hash: header.Hash}, nil
}
