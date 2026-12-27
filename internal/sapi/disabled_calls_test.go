package sapi

import (
	"reflect"
	"testing"
)

func TestDisabledCallsAreTheNamesAsPHPTakesThem(t *testing.T) {
	const calls = "hrtime\tCairo\\Context, Cairo\\Internal\\Waits\njson_decode\tCairo\\Http\\Request\nstrval\tphp/net.php\n"
	hrtime := disabledCall{"hrtime", `Cairo\Context, Cairo\Internal\Waits`}
	strval := disabledCall{"strval", "php/net.php"}
	cases := []struct {
		name, list string
		want       []disabledCall
	}{
		{"none", "", nil},
		{"none that is called", "exec,system", nil},
		{"commas", "exec,strval,system", []disabledCall{strval}},
		{"spaces and commas", " exec, hrtime ,,strval system ", []disabledCall{hrtime, strval}},
		{"twice", "strval strval", []disabledCall{strval}},
		{"a name in capitals is none of PHP's", "Strval,HRTIME", nil},
		{"a part of a name", "strva,json,decode,hrtime2", nil},
		{"a caller is no function", `php/net.php,Cairo\Context`, nil},
		{"other separators are part of a name", "strval;hrtime\thrtime\nstrval", nil},
	}
	for _, c := range cases {
		if got := disabledCalls(c.list, calls); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q names %v, want %v", c.name, c.list, got, c.want)
		}
	}
}
