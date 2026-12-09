package ramune

import (
	"crypto"
	"crypto/mlkem"
	"errors"

	"github.com/i2y/ramune/internal/mlkem512"
)

// mlkemDecapsulationKey is an ML-KEM private key of any parameter set:
// crypto/mlkem's ML-KEM-768 and ML-KEM-1024, or internal/mlkem512's
// ML-KEM-512, which Go does not implement. Bytes is its 64-byte seed.
type mlkemDecapsulationKey interface {
	crypto.Decapsulator
	Bytes() []byte
}

var errMLKEMParameterSet = errors.New("mlkem: unknown parameter set")

// newMLKEMDecapsulationKey makes the private key of the 64-byte seed for
// the parameter set typ ("ml-kem-512", "ml-kem-768" or "ml-kem-1024", as
// Node's asymmetricKeyType names them).
func newMLKEMDecapsulationKey(typ string, seed []byte) (mlkemDecapsulationKey, error) {
	switch typ {
	case "ml-kem-512":
		k, err := mlkem512.NewDecapsulationKey(seed)
		if err != nil {
			return nil, err
		}
		return k, nil
	case "ml-kem-768":
		k, err := mlkem.NewDecapsulationKey768(seed)
		if err != nil {
			return nil, err
		}
		return k, nil
	case "ml-kem-1024":
		k, err := mlkem.NewDecapsulationKey1024(seed)
		if err != nil {
			return nil, err
		}
		return k, nil
	}
	return nil, errMLKEMParameterSet
}

// newMLKEMEncapsulationKey parses the encoded public key of the parameter
// set typ, checking its length and coefficients (FIPS 203, Section 7.2).
func newMLKEMEncapsulationKey(typ string, raw []byte) (crypto.Encapsulator, error) {
	switch typ {
	case "ml-kem-512":
		k, err := mlkem512.NewEncapsulationKey(raw)
		if err != nil {
			return nil, err
		}
		return k, nil
	case "ml-kem-768":
		k, err := mlkem.NewEncapsulationKey768(raw)
		if err != nil {
			return nil, err
		}
		return k, nil
	case "ml-kem-1024":
		k, err := mlkem.NewEncapsulationKey1024(raw)
		if err != nil {
			return nil, err
		}
		return k, nil
	}
	return nil, errMLKEMParameterSet
}

// generateMLKEMKey generates a private key of the parameter set typ.
func generateMLKEMKey(typ string) (mlkemDecapsulationKey, error) {
	switch typ {
	case "ml-kem-512":
		k, err := mlkem512.GenerateKey()
		if err != nil {
			return nil, err
		}
		return k, nil
	case "ml-kem-768":
		k, err := mlkem.GenerateKey768()
		if err != nil {
			return nil, err
		}
		return k, nil
	case "ml-kem-1024":
		k, err := mlkem.GenerateKey1024()
		if err != nil {
			return nil, err
		}
		return k, nil
	}
	return nil, errMLKEMParameterSet
}
