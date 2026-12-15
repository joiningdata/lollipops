//
//    Lollipops diagram generation framework for genetic variations.
//    Copyright (C) 2015 Jeremy Jay <jeremy@pbnjay.com>
//
//    This program is free software: you can redistribute it and/or modify
//    it under the terms of the GNU General Public License as published by
//    the Free Software Foundation, either version 3 of the License, or
//    (at your option) any later version.
//
//    This program is distributed in the hope that it will be useful,
//    but WITHOUT ANY WARRANTY; without even the implied warranty of
//    MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
//    GNU General Public License for more details.
//
//    You should have received a copy of the GNU General Public License
//    along with this program.  If not, see <http://www.gnu.org/licenses/>.

package data

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const InterProMatchesURL = "https://www.ebi.ac.uk/interpro/matches/api/matches/%s"
const InterProLink = "https://www.ebi.ac.uk/interpro/entry/%s/%s"
const maxOverlap = 0.3

var domainSources = map[string]string{
	"Pfam":             "pfam",
	"CDD":              "cdd",
	"PROSITE profiles": "profile",
	"SMART":            "smart",
	"NCBIFAM":          "ncbifam",
}

// GetInterProMatches returns all the InterPro matches of a protein sequence.
func GetInterProMatches(md5 string) ([]InterProMatch, error) {
	resp, err := httpGet(fmt.Sprintf(InterProMatchesURL, md5))
	if err != nil {
		if err, ok := err.(net.Error); ok && err.Timeout() {
			return nil, fmt.Errorf("unable to connect to InterPro. Check your internet connection or try again later")
		}
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("InterPro error: no matches available yet for this sequence (MD5: %s)", md5)
	} else if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("InterPro error: %s", resp.Status)
	}

	r := InterProMatchesResponse{}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("InterPro error: %s", err)
	}
	return r.Matches, nil
}

// GetDomains returns the regions to draw, sorted by position.
// If database is "interpro", a non-redundant set of domains and repeats is
// selected from all domain sources. Otherwise, all Pfam matches are returned,
// regardless of their type.
func GetDomains(database string, matches []InterProMatch) []GraphicFeature {
	var domains []domain
	for _, m := range matches {
		slug, ok := domainSources[m.Source]
		if !ok {
			continue
		} else if database == "interpro" {
			if !isDomain(m.Signature) {
				continue
			}
		} else if m.Source != "Pfam" {
			continue
		}

		for _, l := range m.Locations {
			domains = append(domains, domain{m.Signature, l.Fragments, slug})
		}
	}

	if database == "interpro" {
		domains = selectDomains(domains)
	}

	var gs []GraphicFeature
	for _, d := range domains {
		sig := d.signature
		name := firstNonEmpty(sig.Name, sig.Accession)
		for _, f := range d.fragments {
			gs = append(gs, GraphicFeature{
				Text:  name,
				Type:  strings.ToLower(matchType(sig)),
				Start: json.Number(strconv.Itoa(f.Start)),
				End:   json.Number(strconv.Itoa(f.End)),
				Link:  fmt.Sprintf(InterProLink, d.slug, sig.Accession),
				Metadata: GraphicMetadata{
					Description: firstNonEmpty(sig.Description, name),
					Identifier:  sig.Accession,
				},
			})
		}
	}

	sort.SliceStable(gs, func(i, j int) bool {
		start1, _ := gs[i].Start.Int64()
		start2, _ := gs[j].Start.Int64()

		if start1 != start2 {
			return start1 < start2
		}

		end1, _ := gs[i].End.Int64()
		end2, _ := gs[j].End.Int64()
		return end1 < end2
	})

	hexColors := [14]string{
		"#2DCF00", "#FF5353", "#5B5BFF", "#EBD61D", "#BA21E0", "#FF9C42", "#FF7DFF",
		"#B9264F", "#BABA21", "#C48484", "#1F88A7", "#CAFEB8", "#4A9586", "#CEB86C",
	}

	for i := 0; i < len(gs); i++ {
		gs[i].Color = hexColors[i%len(hexColors)]
	}

	return gs
}

type domain struct {
	signature InterProSignature
	fragments []InterProFragment
	slug      string
}

func (d domain) isIntegrated() bool {
	return d.signature.Entry != nil
}

func (d domain) length() int {
	n := 0
	for _, f := range d.fragments {
		n += f.End - f.Start + 1
	}
	return n
}

func (d domain) isRedundant(other domain) bool {
	shared := 0
	for _, a := range d.fragments {
		for _, b := range other.fragments {
			start, end := a.Start, a.End
			if b.Start > start {
				start = b.Start
			}
			if b.End < end {
				end = b.End
			}
			if start <= end {
				shared += end - start + 1
			}
		}
	}

	shortest := d.length()
	if n := other.length(); n < shortest {
		shortest = n
	}
	return shared > 0 && float64(shared) >= maxOverlap*float64(shortest)
}

// selectDomains returns a non-redundant set of domains. Domains integrated in an
// InterPro entry always have priority over unintegrated ones, then the longest
// domains are prefered.
func selectDomains(domains []domain) []domain {
	sort.SliceStable(domains, func(i, j int) bool {
		if a, b := domains[i].isIntegrated(), domains[j].isIntegrated(); a != b {
			return a
		}
		return domains[i].length() > domains[j].length()
	})

	var selected []domain
next:
	for _, d := range domains {
		for _, s := range selected {
			if d.isRedundant(s) {
				continue next
			}
		}
		selected = append(selected, d)
	}
	return selected
}

// GetMotifs returns the disordered, signal peptide, coiled-coil, and
// transmembrane regions.
func GetMotifs(matches []InterProMatch) []GraphicFeature {
	var gs []GraphicFeature
	for _, m := range matches {
		motif := motifType(m)
		if motif == "" {
			continue
		}

		for _, l := range m.Locations {
			if motif == "disorder" && l.SeqFeature != "" {
				// compositional bias within a disordered region
				continue
			}

			for _, f := range l.Fragments {
				gs = append(gs, GraphicFeature{
					Color: "#CCCCCC",
					Type:  motif,
					Start: json.Number(strconv.Itoa(f.Start)),
					End:   json.Number(strconv.Itoa(f.End)),
				})
			}
		}
	}
	return gs
}

// motifType returns the key of MotifNames for a match, or an empty string if
// the match is not a motif.
func motifType(m InterProMatch) string {
	switch m.Source {
	case "MobiDB-lite":
		return "disorder"
	case "SignalP":
		// all sequences are also analyzed with the model for other organisms
		if strings.HasSuffix(m.Model, "_eukarya") {
			return "sig_p"
		}
	case "COILS":
		return "coiled_coil"
	case "TMbed":
		// TMbed also predicts signal peptides
		if strings.HasPrefix(m.Signature.Accession, "TM") {
			return "transmembrane"
		}
	}
	return ""
}

// matchType returns the type of the InterPro entry the signature is integrated
// in, or the type of the signature itself if it's not integrated.
func matchType(s InterProSignature) string {
	if s.Entry != nil {
		return s.Entry.Type
	}
	return s.Type
}

func isDomain(s InterProSignature) bool {
	t := strings.ToLower(matchType(s))
	return t == "domain" || t == "repeat"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
