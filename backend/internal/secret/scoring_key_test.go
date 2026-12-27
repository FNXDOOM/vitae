package secret

import (
	"errors"
	"testing"
)

const fixtureScoringEnvelope = "v1.CgsMDQ4PEBESExQV.t0xj_dKi8o-LBEVloDTihH4QXKt7sz81koOAhJ48muKQA3Q"

func TestScoringSecretPurpose(t *testing.T){
	value,err:=DecryptScoringAPIKey(fixtureScoringEnvelope,"fixture-master-secret")
	if err!=nil || value!="fixture-scoring-key" {t.Fatalf("scoring key = %v",err)}
	if _,err:=DecryptAPIKey(fixtureScoringEnvelope,"fixture-master-secret");!errors.Is(err,ErrUnreadable){t.Fatalf("main-purpose key accepted scoring envelope: %v",err)}
	if _,err:=DecryptScoringAPIKey(fixtureScoringEnvelope,"other-master-secret");!errors.Is(err,ErrUnreadable){t.Fatalf("wrong secret accepted scoring envelope: %v",err)}
}
