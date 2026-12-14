package geodns

import (
	"strconv"
	"strings"
)

// countryCentres is a point near where most of each country's people live, by ISO 3166-1 code:
// latitude, longitude. Country-level is all GeoDNS needs to pick between edges in a handful of
// regions, so a large country gets its biggest cluster of people, not its geographic centre.
var countryCentres = parseCentres(`
AD 42.5 1.5
AE 24.8 55.0
AF 34.5 69.2
AG 17.1 -61.8
AL 41.2 19.9
AM 40.2 44.5
AO -10.5 14.5
AR -34.0 -61.0
AT 48.0 15.0
AU -31.5 147.0
AZ 40.4 49.6
BA 44.0 18.0
BB 13.1 -59.6
BD 23.7 90.4
BE 50.8 4.4
BF 12.4 -1.5
BG 42.7 25.0
BH 26.1 50.6
BI -3.4 29.9
BJ 7.5 2.4
BN 4.9 114.9
BO -17.0 -65.0
BR -18.0 -46.0
BS 25.0 -77.4
BT 27.5 90.4
BW -24.0 25.5
BY 53.7 27.9
BZ 17.2 -88.5
CA 45.0 -77.0
CD -4.3 15.3
CF 4.4 18.6
CG -4.3 15.3
CH 47.0 8.0
CI 6.8 -5.3
CL -34.0 -71.0
CM 4.5 11.5
CN 31.0 113.0
CO 5.0 -74.5
CR 9.9 -84.1
CU 22.0 -79.5
CV 15.0 -23.6
CY 35.1 33.4
CZ 49.8 15.5
DE 51.0 9.5
DJ 11.6 43.1
DK 55.7 11.0
DM 15.4 -61.4
DO 18.8 -70.2
DZ 35.5 3.5
EC -1.5 -78.5
EE 59.0 25.5
EG 30.0 31.2
ER 15.3 38.9
ES 40.0 -3.7
ET 9.0 38.7
FI 61.5 25.0
FJ -17.8 178.0
FM 6.9 158.2
FR 47.0 2.5
GA 0.4 9.5
GB 52.5 -1.5
GD 12.1 -61.7
GE 41.7 44.8
GH 6.5 -1.0
GM 13.4 -16.6
GN 10.0 -12.0
GQ 3.7 8.8
GR 38.5 23.5
GT 14.6 -90.5
GW 11.9 -15.6
GY 6.8 -58.2
HK 22.3 114.2
HN 15.0 -87.5
HR 45.5 16.0
HT 18.8 -72.5
HU 47.3 19.3
ID -6.5 108.0
IE 53.3 -7.5
IL 32.0 34.9
IN 22.0 79.0
IQ 33.3 44.4
IR 34.0 52.0
IS 64.1 -21.9
IT 42.5 12.5
JM 18.1 -77.3
JO 31.9 35.9
JP 35.5 137.0
KE -0.5 37.0
KG 42.0 74.5
KH 11.8 104.9
KI 1.4 173.0
KM -11.7 43.3
KN 17.3 -62.7
KP 39.0 125.8
KR 37.0 127.5
KW 29.3 47.9
KZ 46.0 70.0
LA 18.0 103.0
LB 33.9 35.7
LC 13.9 -61.0
LI 47.2 9.5
LK 7.3 80.2
LR 6.4 -10.3
LS -29.5 27.9
LT 55.0 24.0
LU 49.6 6.1
LV 56.9 24.6
LY 32.0 15.0
MA 33.0 -6.8
MC 43.7 7.4
MD 47.0 28.8
ME 42.6 19.3
MG -19.0 47.0
MH 7.1 171.2
MK 41.6 21.5
ML 13.0 -7.0
MM 19.0 96.0
MN 47.9 106.9
MO 22.2 113.5
MR 18.1 -15.9
MT 35.9 14.4
MU -20.2 57.5
MV 4.2 73.5
MW -14.0 34.0
MX 20.5 -100.0
MY 3.5 102.0
MZ -19.0 35.0
NA -22.6 17.1
NE 13.5 2.1
NG 8.0 6.0
NI 12.5 -86.0
NL 52.2 5.3
NO 60.5 9.5
NP 27.7 85.3
NR -0.5 166.9
NZ -38.5 175.5
OM 23.6 58.4
PA 9.0 -79.5
PE -10.0 -76.5
PG -6.5 146.0
PH 13.0 122.0
PK 30.0 71.5
PL 52.0 19.5
PR 18.3 -66.3
PS 31.9 35.2
PT 39.5 -8.5
PW 7.5 134.6
PY -25.3 -57.6
QA 25.3 51.5
RO 45.5 25.5
RS 44.5 20.5
RU 55.0 42.0
RW -1.9 30.1
SA 24.0 45.0
SB -9.4 160.0
SC -4.6 55.5
SD 15.0 32.5
SE 59.0 16.0
SG 1.35 103.8
SI 46.1 14.8
SK 48.7 19.5
SL 8.5 -12.0
SM 43.9 12.5
SN 14.5 -15.5
SO 3.5 45.0
SR 5.8 -55.2
SS 6.0 31.0
ST 0.3 6.7
SV 13.7 -89.2
SY 34.5 37.0
SZ -26.5 31.5
TD 12.1 15.0
TG 7.5 1.2
TH 14.5 101.0
TJ 38.6 69.5
TL -8.6 125.6
TM 38.0 58.4
TN 36.0 10.0
TO -21.1 -175.2
TR 39.5 32.0
TT 10.6 -61.3
TV -8.5 179.2
TW 24.0 121.0
TZ -6.5 37.0
UA 49.0 31.0
UG 0.8 32.5
US 37.5 -92.0
UY -34.6 -56.0
UZ 41.0 67.5
VA 41.9 12.5
VC 13.2 -61.2
VE 9.0 -67.5
VN 16.0 106.0
VU -16.0 167.5
WS -13.8 -172.0
XK 42.6 21.0
YE 15.0 45.5
ZA -27.0 28.0
ZM -14.0 28.0
ZW -18.5 30.5
`)

func parseCentres(table string) map[string][2]float64 {
	out := map[string][2]float64{}
	for line := range strings.SplitSeq(strings.TrimSpace(table), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			panic("geodns: bad centre line " + line)
		}
		lat, err1 := strconv.ParseFloat(fields[1], 64)
		lon, err2 := strconv.ParseFloat(fields[2], 64)
		if err1 != nil || err2 != nil {
			panic("geodns: bad centre line " + line)
		}
		out[fields[0]] = [2]float64{lat, lon}
	}
	return out
}
