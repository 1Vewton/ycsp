import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../src/api/tasks', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../src/api/tasks')>()
  return {
    ...actual,
    createTask: vi.fn(),
  }
})

import { createTask } from '../src/api/tasks'
import PredictView from '../src/views/PredictView.vue'
import { taskSnapshot } from './fixtures'

const createTaskMock = vi.mocked(createTask)

beforeEach(() => {
  createTaskMock.mockReset()
})

async function mountPredictView() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/predict', component: PredictView },
      { path: '/result/:taskId', name: 'result', component: { template: '<div />' } },
    ],
  })
  await router.push('/predict')
  await router.isReady()

  const wrapper = mount(PredictView, { global: { plugins: [router] } })
  await wrapper.find('.formula-field').setValue('NaCl')
  await nextTick()
  return { wrapper, router }
}

describe('PredictView 的匿名任务令牌', () => {
  it('创建匿名任务后把令牌放进结果页地址', async () => {
    createTaskMock.mockResolvedValue(
      taskSnapshot('pending', { access_token: 'anonymous-token' }),
    )
    const { wrapper, router } = await mountPredictView()

    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(createTaskMock).toHaveBeenCalledWith('NaCl')
    expect(router.currentRoute.value.fullPath).toBe('/result/7?token=anonymous-token')
  })

  it('登录任务没有令牌时结果页地址保持原样', async () => {
    createTaskMock.mockResolvedValue(taskSnapshot('pending'))
    const { wrapper, router } = await mountPredictView()

    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(router.currentRoute.value.fullPath).toBe('/result/7')
  })
})