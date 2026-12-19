<script setup lang="ts">
defineOptions({ name: 'Home' })
</script>

<template>
  <div class="h5-page home-page">
    <div class="home-hero">
      <div class="brand-chip">UWUM ELITE</div>
      <h1>优舞盟精英赛</h1>
      <p>公共赛事服务入口</p>
    </div>
    <div class="home-card">
      <h2>如何进入</h2>
      <p>请通过赛事组委会发送的专属链接进入抽签页或音频核对页，无需注册登录。</p>
      <ul>
        <li><strong>抽签链接</strong>：<code>/lottery/{token}</code></li>
        <li><strong>音频核对链接</strong>：<code>/audio-review/{token}</code></li>
      </ul>
      <p class="muted">链接即访问凭据，请勿转发给无关人员。</p>
    </div>
  </div>
</template>
