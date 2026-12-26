package grpchandlers

import (
	"strconv"

	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw600r/v1"
)

// linesSent are the input-capable fields of LINREC in a request, by proto field name.
func linesSent(req *pb.Nw600RLinrecRequest) map[string]string {
	m := map[string]string{"l0prt": req.GetL0Prt()}

	m["lprd01"], m["lqty01"] = strconv.FormatInt(req.GetLprd01(), 10), strconv.FormatInt(req.GetLqty01(), 10)
	m["lprc01"], m["ldsc01"] = decimalOrZero(req.GetLprc01()), strconv.FormatInt(req.GetLdsc01(), 10)
	m["lprd02"], m["lqty02"] = strconv.FormatInt(req.GetLprd02(), 10), strconv.FormatInt(req.GetLqty02(), 10)
	m["lprc02"], m["ldsc02"] = decimalOrZero(req.GetLprc02()), strconv.FormatInt(req.GetLdsc02(), 10)
	m["lprd03"], m["lqty03"] = strconv.FormatInt(req.GetLprd03(), 10), strconv.FormatInt(req.GetLqty03(), 10)
	m["lprc03"], m["ldsc03"] = decimalOrZero(req.GetLprc03()), strconv.FormatInt(req.GetLdsc03(), 10)
	m["lprd04"], m["lqty04"] = strconv.FormatInt(req.GetLprd04(), 10), strconv.FormatInt(req.GetLqty04(), 10)
	m["lprc04"], m["ldsc04"] = decimalOrZero(req.GetLprc04()), strconv.FormatInt(req.GetLdsc04(), 10)
	m["lprd05"], m["lqty05"] = strconv.FormatInt(req.GetLprd05(), 10), strconv.FormatInt(req.GetLqty05(), 10)
	m["lprc05"], m["ldsc05"] = decimalOrZero(req.GetLprc05()), strconv.FormatInt(req.GetLdsc05(), 10)
	m["lprd06"], m["lqty06"] = strconv.FormatInt(req.GetLprd06(), 10), strconv.FormatInt(req.GetLqty06(), 10)
	m["lprc06"], m["ldsc06"] = decimalOrZero(req.GetLprc06()), strconv.FormatInt(req.GetLdsc06(), 10)
	m["lprd07"], m["lqty07"] = strconv.FormatInt(req.GetLprd07(), 10), strconv.FormatInt(req.GetLqty07(), 10)
	m["lprc07"], m["ldsc07"] = decimalOrZero(req.GetLprc07()), strconv.FormatInt(req.GetLdsc07(), 10)
	m["lprd08"], m["lqty08"] = strconv.FormatInt(req.GetLprd08(), 10), strconv.FormatInt(req.GetLqty08(), 10)
	m["lprc08"], m["ldsc08"] = decimalOrZero(req.GetLprc08()), strconv.FormatInt(req.GetLdsc08(), 10)
	m["lprd09"], m["lqty09"] = strconv.FormatInt(req.GetLprd09(), 10), strconv.FormatInt(req.GetLqty09(), 10)
	m["lprc09"], m["ldsc09"] = decimalOrZero(req.GetLprc09()), strconv.FormatInt(req.GetLdsc09(), 10)
	m["lprd10"], m["lqty10"] = strconv.FormatInt(req.GetLprd10(), 10), strconv.FormatInt(req.GetLqty10(), 10)
	m["lprc10"], m["ldsc10"] = decimalOrZero(req.GetLprc10()), strconv.FormatInt(req.GetLdsc10(), 10)
	return m
}

// setLines fills the ten line groups of a LINREC response from the program's values.
func setLines(out *pb.Nw600RLinrecResponse, v map[string]string, p *parser) {
	out.Lprd01, out.Lnam01, out.Lqty01 = p.i64(v["lprd01"]), v["lnam01"], p.i64(v["lqty01"])
	out.Lprc01, out.Ldsc01, out.Lext01 = v["lprc01"], p.i64(v["ldsc01"]), v["lext01"]
	out.Lprd02, out.Lnam02, out.Lqty02 = p.i64(v["lprd02"]), v["lnam02"], p.i64(v["lqty02"])
	out.Lprc02, out.Ldsc02, out.Lext02 = v["lprc02"], p.i64(v["ldsc02"]), v["lext02"]
	out.Lprd03, out.Lnam03, out.Lqty03 = p.i64(v["lprd03"]), v["lnam03"], p.i64(v["lqty03"])
	out.Lprc03, out.Ldsc03, out.Lext03 = v["lprc03"], p.i64(v["ldsc03"]), v["lext03"]
	out.Lprd04, out.Lnam04, out.Lqty04 = p.i64(v["lprd04"]), v["lnam04"], p.i64(v["lqty04"])
	out.Lprc04, out.Ldsc04, out.Lext04 = v["lprc04"], p.i64(v["ldsc04"]), v["lext04"]
	out.Lprd05, out.Lnam05, out.Lqty05 = p.i64(v["lprd05"]), v["lnam05"], p.i64(v["lqty05"])
	out.Lprc05, out.Ldsc05, out.Lext05 = v["lprc05"], p.i64(v["ldsc05"]), v["lext05"]
	out.Lprd06, out.Lnam06, out.Lqty06 = p.i64(v["lprd06"]), v["lnam06"], p.i64(v["lqty06"])
	out.Lprc06, out.Ldsc06, out.Lext06 = v["lprc06"], p.i64(v["ldsc06"]), v["lext06"]
	out.Lprd07, out.Lnam07, out.Lqty07 = p.i64(v["lprd07"]), v["lnam07"], p.i64(v["lqty07"])
	out.Lprc07, out.Ldsc07, out.Lext07 = v["lprc07"], p.i64(v["ldsc07"]), v["lext07"]
	out.Lprd08, out.Lnam08, out.Lqty08 = p.i64(v["lprd08"]), v["lnam08"], p.i64(v["lqty08"])
	out.Lprc08, out.Ldsc08, out.Lext08 = v["lprc08"], p.i64(v["ldsc08"]), v["lext08"]
	out.Lprd09, out.Lnam09, out.Lqty09 = p.i64(v["lprd09"]), v["lnam09"], p.i64(v["lqty09"])
	out.Lprc09, out.Ldsc09, out.Lext09 = v["lprc09"], p.i64(v["ldsc09"]), v["lext09"]
	out.Lprd10, out.Lnam10, out.Lqty10 = p.i64(v["lprd10"]), v["lnam10"], p.i64(v["lqty10"])
	out.Lprc10, out.Ldsc10, out.Lext10 = v["lprc10"], p.i64(v["ldsc10"]), v["lext10"]
}

// setLineIndicators sets ind_61 to ind_70 from the range LineInd holds (61 at index 0).
func setLineIndicators(out *pb.Nw600RLinrecResponse, ind string) {
	out.Ind_61 = ind[0] == '1'
	out.Ind_62 = ind[1] == '1'
	out.Ind_63 = ind[2] == '1'
	out.Ind_64 = ind[3] == '1'
	out.Ind_65 = ind[4] == '1'
	out.Ind_66 = ind[5] == '1'
	out.Ind_67 = ind[6] == '1'
	out.Ind_68 = ind[7] == '1'
	out.Ind_69 = ind[8] == '1'
	out.Ind_70 = ind[9] == '1'
}
