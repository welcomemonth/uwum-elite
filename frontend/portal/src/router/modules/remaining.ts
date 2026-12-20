const Layout = () => import("@/layout/index.vue");

export default [
  // 抽签 H5（免登录，通过链接 token 访问，不使用管理端布局）
  {
    path: "/lottery/:token",
    name: "LotteryH5",
    component: () => import("@/views/lottery/index.vue"),
    meta: {
      title: "抽签",
      showLink: false,
      noCache: true,
      public: true
    }
  },
  // 音频核对 H5（免登录，通过链接 token 访问，不使用管理端布局）
  {
    path: "/audio-review/:token",
    name: "AudioReviewH5",
    component: () => import("@/views/audio-review/index.vue"),
    meta: {
      title: "音频核对",
      showLink: false,
      noCache: true,
      public: true
    }
  },
  {
    path: "/login",
    name: "Login",
    component: () => import("@/views/login/index.vue"),
    meta: {
      title: "登录",
      showLink: false
    }
  },
  // 全屏403（无权访问）页面
  {
    path: "/access-denied",
    name: "AccessDenied",
    component: () => import("@/views/error/403.vue"),
    meta: {
      title: "403",
      showLink: false
    }
  },
  // 全屏500（服务器出错）页面
  {
    path: "/server-error",
    name: "ServerError",
    component: () => import("@/views/error/500.vue"),
    meta: {
      title: "500",
      showLink: false
    }
  },
  {
    path: "/redirect",
    component: Layout,
    meta: {
      title: "加载中...",
      showLink: false
    },
    children: [
      {
        path: "/redirect/:path(.*)",
        name: "Redirect",
        component: () => import("@/layout/redirect.vue")
      }
    ]
  }
] satisfies Array<RouteConfigsTable>;
