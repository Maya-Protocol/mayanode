//go:build !regtest && !mocknet && !testnet
// +build !regtest,!mocknet,!testnet

package constants

import (
	"testing"

	"gitlab.com/mayachain/mayanode/chain/zec/go/zec"
	. "gopkg.in/check.v1"
)

const hardcodedUFVK = "uview1udx4mpwqq8swsz023gqjt5kh8tdjmm3nlj69veyyrnzm8j6mskp8newt4e0tsrh45ahndnefddvrr7htlet9f3vr5yh4ftjd0wa2rm9hfmtzhh782g9g5hsahn9cz8ursyq32z0gdzpcv7nm6mm0chw3k9uvac2upfc25l3xte8kq2fqttk0xkvq47w6hdxkjpjlhu0j2egacj50sq7685uvwrxj5udplmx9ln2katmta9ve6a7wxapg56t5pt0dfyt3kutvt6wa0ln9w6f7vvtk7zmzvtuku84h9yd8ghjxvs4tj30ehrnu7fumxudpmpjcpj5w342nhe6gh8du680hj4tztp0tlwcm4pj8cxn5xl6hk4j9qnhm9yhmhpwafsp8k88ktrah6e40kwm554avxjy9yt5jzv26e8hm8qcy7dv2cx263kvugd8llg88gu4ndje996rwusgkgjgqe4trwkn0vl29gghsu8nu5hm9fespv5nsqmwr"

func TestPackage(t *testing.T) { TestingT(t) }

type ConstantsSuite struct{}

var _ = Suite(&ConstantsSuite{})

func (s *ConstantsSuite) Test010(c *C) {
	consts := NewConstantValue010()
	c.Check(consts.GetInt64Value(PoolCycle), Equals, int64(43200))
}

func (s *ConstantsSuite) TestUIVK(c *C) {
	consts := NewConstantValueVCUR()
	uivk := consts.GetStringValue(ZECUIVK)
	ua := consts.GetStringValue(ZECUnifiedAddress)
	match, err := zec.UivkMatchesUnifiedAddress(uivk, ua, zec.NetworkMain)
	c.Assert(err, IsNil, Commentf("UIVK: %s, UA: %s", uivk, ua))
	c.Assert(match, Equals, true, Commentf("UIVK: %s, UA: %s", uivk, ua))
}

func (s *ConstantsSuite) TestUIVKSourcedFromUFVKExternalBranch(c *C) {
	consts := NewConstantValueVCUR()
	uivk := consts.GetStringValue(ZECUIVK)
	ua := consts.GetStringValue(ZECUnifiedAddress)

	derived, err := zec.DeriveUivkFromUfvk(hardcodedUFVK, zec.NetworkMain)
	c.Assert(err, IsNil, Commentf("failed to derive UIVK from UFVK: %s", err))
	c.Assert(derived, Equals, uivk, Commentf("derived UIVK: %s, constant UIVK: %s", derived, uivk))

	// verify the derived UIVK and UA match
	match, err := zec.UivkMatchesUnifiedAddress(derived, ua, zec.NetworkMain)
	c.Assert(err, IsNil, Commentf("UIVK: %s, UA: %s", derived, ua))
	c.Assert(match, Equals, true, Commentf("UIVK: %s, UA: %s", derived, ua))
}
