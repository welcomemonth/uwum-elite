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
  // 评委评分 H5（免登录，通过链接 token 访问，不使用管理端布局）
  {
    path: "/judge/:token",
    name: "JudgeH5",
    component: () => import("@/views/judge/index.vue"),
    meta: {
      title: "评委评分",
      showLink: false,
      noCache: true,
      public: true
    }
  },
  // 机构端登录（免登录，使用机构独立 Bearer token）
  {
    path: "/institution/login",
    name: "InstitutionLogin",
    component: () => import("@/views/institution/login/index.vue"),
    meta: {
      title: "机构登录",
      showLink: false,
      noCache: true,
      public: true
    }
  },
  // 机构端（机构账号登录后使用，不使用管理端布局）
  {
    path: "/institution",
    name: "Institution",
    component: () => import("@/views/institution/layout/index.vue"),
    redirect: "/institution/overview",
    meta: {
      title: "机构端",
      showLink: false,
      noCache: true
    },
    children: [
      {
        path: "overview",
        name: "InstitutionOverview",
        component: () => import("@/views/institution/overview/index.vue"),
        meta: { title: "机构概览" }
      },
      {
        path: "attributions",
        name: "InstitutionAttributions",
        component: () =>
          import("@/views/institution/attributions/index.vue"),
        meta: { title: "学员归属" }
      },
      {
        path: "claims",
        name: "InstitutionClaims",
        component: () => import("@/views/institution/claims/index.vue"),
        meta: { title: "学生认领" }
      },
      {
        path: "commissions",
        name: "InstitutionCommissions",
        component: () => import("@/views/institution/commissions/index.vue"),
        meta: { title: "佣金明细" }
      },
      {
        path: "balance",
        name: "InstitutionBalance",
        component: () => import("@/views/institution/balance/index.vue"),
        meta: { title: "余额与流水" }
      },
      {
        path: "withdrawals",
        name: "InstitutionWithdrawals",
        component: () => import("@/views/institution/withdrawals/index.vue"),
        meta: { title: "提现管理" }
      },
      {
        path: "payout-accounts",
        name: "InstitutionPayoutAccounts",
        component: () =>
          import("@/views/institution/payout-accounts/index.vue"),
        meta: { title: "收款账户" }
      }
    ]
  },
  // 模板演示登录页已下线（mock 已关闭），统一跳转机构端登录页
  {
    path: "/login",
    name: "Login",
    redirect: "/institution/login",
    meta: {
      title: "机构登录",
      showLink: false,
      public: true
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
