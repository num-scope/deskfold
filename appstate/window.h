#include <stdlib.h>

// df_access 返回当前进程是否获得辅助功能授权
int df_access(void);
// df_windows 接收换行分隔的应用标识，空字符串代表不限制应用
// 成功时返回由调用方负责 free 的 JSON 字符串，失败时返回 NULL
char *df_windows(const char *bundles);
// df_arrange 返回 1 表示已匹配并满足布局要求，2 表示已匹配但布局有偏差
// 返回 0 表示未匹配或操作异常，-1 表示未获得辅助功能权限
int df_arrange(const char *identifier,const char *title,const char *document,int x,int y,int w,int h);

// df_running 返回匹配应用的进程号，没有运行实例时返回 0
int df_running(const char *identifier);
