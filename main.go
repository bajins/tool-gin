package main

import "log"

// main 设置日志格式并启动服务
func main() {
	// --- 设置日志初始化参数 开启文件名和行号显示 ---
	// 使用 | (位或运算符) 来组合多个标志
	// log.LstdFlags 包含了日期和时间 (log.Ldate | log.Ltime)
	// log.Lshortfile 简要文件路径，log.Llongfile 完整文件路径
	log.SetFlags(log.Lshortfile | log.LstdFlags)
	run()
}
