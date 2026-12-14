package routing

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkRouteTableParse(b *testing.B) {
	var data strings.Builder
	data.WriteString("活动路由:\r\n")
	for i := range 1000 {
		fmt.Fprintf(&data, " 10.%d.%d.0  255.255.255.0  192.0.2.1  192.0.2.3  25\r\n", i/256, i%256)
	}
	data.WriteString("永久路由:\r\n 10.0.0.0  255.255.255.0  192.0.2.1  5\r\n")
	input := data.String()
	b.SetBytes(int64(len(input)))
	b.ReportAllocs()
	for b.Loop() {
		rows := ParseTable(input)
		if len(rows) != 1001 || !rows[1000].Persistent {
			b.Fatalf("路由表解析结果异常：%d 行", len(rows))
		}
	}
}
