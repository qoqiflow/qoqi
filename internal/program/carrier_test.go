package program

import "testing"

func TestWithoutCarrier(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"fn(Hold,String,std.flow.Queue)->{std.result.Result.Ok|std.result.Result.Err#std.result.Result<String,Problem>}", "fn(Hold,String)->{std.result.Result.Ok|std.result.Result.Err#std.result.Result<String,Problem>}"},
		{"fn(std.flow.Queue)->void", "fn()->void"},
		{"fn([{A|B}],fn(Int,Int)->Int,std.flow.Queue)->Int", "fn([{A|B}],fn(Int,Int)->Int)->Int"},
	} {
		if got := WithoutCarrier(c.in); got != c.want {
			t.Errorf("%s\n  want %s\n   got %s", c.in, c.want, got)
		}
	}
}
