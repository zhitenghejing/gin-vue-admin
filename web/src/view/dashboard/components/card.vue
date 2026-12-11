<template>
  <section class="dashboard-card">
    <h2 v-if="title" class="dashboard-card-title">{{ title }}</h2>
    <slot />
  </section>
</template>

<script setup>
  defineProps({
    title: {
      type: String,
      default: ''
    }
  })
</script>

<style scoped>
.dashboard-card {
  min-width: 0;
  padding: var(--gva-content-gap);
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius);
  color: var(--gva-text);
  background: var(--gva-surface);
}

.dashboard-card-title {
  margin: 0 0 12px;
  font-size: 16px;
  font-weight: 600;
}
</style>

