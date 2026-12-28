# NEEDS-ATTENTION

原因：infra-2

格子 refill-1 的结论触发了停机规则

面板（尝试 4/1000，活格 0，连续基础设施故障 2）：
- refill-1 [refill] running rules file: open /var/folders/pp/fxjbgpyd5nj18lm02mwmb1_80000gn/T/go-build404330（重试 0）


流水尾部：
- {"ts":"2026-12-28T03:59:34Z","cell":"refill-1","attempt":1,"kind":"infra","note":"rules file: open /var/folders/pp/fxjbgpyd5nj18lm02mwmb1_80000gn/T/go-build4173772685/rules.md: no such file or directory |"}
- {"ts":"2026-12-28T03:59:34Z","cell":"refill-1","attempt":2,"kind":"infra","note":"rules file: open /var/folders/pp/fxjbgpyd5nj18lm02mwmb1_80000gn/T/go-build4173772685/rules.md: no such file or directory |"}
- {"ts":"2026-12-28T03:59:45Z","cell":"refill-1","attempt":3,"kind":"infra","note":"rules file: open /var/folders/pp/fxjbgpyd5nj18lm02mwmb1_80000gn/T/go-build4043300469/rules.md: no such file or directory |"}
- {"ts":"2026-12-28T03:59:45Z","cell":"refill-1","attempt":4,"kind":"infra","note":"rules file: open /var/folders/pp/fxjbgpyd5nj18lm02mwmb1_80000gn/T/go-build4043300469/rules.md: no such file or directory |"}

日志目录：wd/logs
