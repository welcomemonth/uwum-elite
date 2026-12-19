<template>
  <a-config-provider :theme="theme">
    <RouterView />
  </a-config-provider>
</template>

<script setup lang="ts">
const theme = {
  token: {
    colorPrimary: '#7624F4',
    colorInfo: '#7624F4',
    colorBgLayout: '#FDFDFD',
    colorBgContainer: '#FFFFFF',
    colorBorder: '#EAEAEA',
    colorTextHeading: '#03080A',
    colorText: '#1B2022',
    colorTextSecondary: '#505456',
    colorTextTertiary: '#6F7273',
    borderRadius: 8,
    borderRadiusLG: 8,
    controlHeight: 36,
    fontFamily:
      "Inter, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', Arial, sans-serif",
  },
  components: {
    Table: {
      headerBg: '#FFFFFF',
      headerBorderRadius: 0,
      borderColor: '#EAEAEA',
      rowHoverBg: '#F8F8F8',
      cellPaddingBlock: 12,
    },
  },
}
</script>