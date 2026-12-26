// Package application holds the use cases of NW490R: the LOAD subroutine and the READC
// selection loop.
package application

import (
	"context"
	"fmt"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw490r/domain"
	"milton_prism/core/services/nw490r/ports"
	"milton_prism/pkg/rpgops"
)

// Service runs the program's calculations.
type Service struct {
	repo ports.ProductRepository
}

// NewService builds the service over its repository port.
func NewService(repo ports.ProductRepository) *Service { return &Service{repo: repo} }

// Loaded is the result of LOAD: the subfile rows and the display indicators it sets.
type Loaded struct {
	Rows []domain.ListRow
	// SubfileDisplay is indicator 31 (SFLDSP): on when RRN > 0.
	SubfileDisplay bool
	// SubfileDisplayCtl is indicator 32 (SFLDSPCTL), always on after LOAD.
	SubfileDisplayCtl bool
	// SubfileClear is indicator 33 (SFLCLR): set on, written, then set off by LOAD.
	SubfileClear bool
	// SubfileEnd is indicator 34 (SFLEND), always on after LOAD.
	SubfileEnd bool
}

// Load is LOAD: SETON 33, WRITE W1CTL (clear), SETOFF 31 33, read up to 300 products
// from the key POSKEY into W1SFL, SETON 32 34, and SETON 31 when RRN > 0.
func (s *Service) Load(ctx context.Context, pos string) (Loaded, error) {
	if err := domain.CheckPos(pos); err != nil {
		return Loaded{}, err
	}
	products, err := s.repo.ReadFrom(ctx, pos, domain.SubfileSize)
	if err != nil {
		return Loaded{}, err
	}
	out := Loaded{SubfileDisplayCtl: true, SubfileEnd: true}
	for _, p := range products {
		if len(out.Rows) >= domain.SubfileSize { // RRN ANDLT 300
			break
		}
		// Z-ADD PMPRD# W1KEY: both 5,0, nothing is lost.
		key, err := rpgops.ZAdd(domain.PkeyPic(), p.Number.Num(), false)
		if err != nil {
			return Loaded{}, fmt.Errorf("nw490r: W1KEY: %w", err)
		}
		out.Rows = append(out.Rows, domain.ListRow{Key: key.Dec, Name: domain.FitName(p.Name)})
	}
	out.SubfileDisplay = len(out.Rows) > 0
	return out, nil
}

// Choose is the READC W1SFL loop: the first changed row whose W1OPT is '1' sets PKEY
// to its W1KEY (Z-ADD) and the program ends. selected is false when no row chose.
// pkey is returned unchanged then.
func (s *Service) Choose(pkey cobolnum.Dec, changed []domain.Option) (cobolnum.Dec, bool, error) {
	for _, row := range changed {
		if row.Opt != domain.OptSelect {
			continue
		}
		w1key, _, err := domain.PkeyPic().ParseDec(row.Key, cobolnum.Truncation)
		if err != nil {
			return pkey, false, fmt.Errorf("nw490r: W1KEY %q: %w", row.Key, err)
		}
		res, err := rpgops.ZAdd(domain.PkeyPic(), w1key.Num(), false)
		if err != nil {
			return pkey, false, fmt.Errorf("nw490r: PKEY: %w", err)
		}
		return res.Dec, true, nil
	}
	return pkey, false, nil
}
