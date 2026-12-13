import { useEffect, useState } from 'react'
import { Alert, Button, Form, Input, Modal, Progress, Select, Space, Table, Tag, message } from 'antd'
import { BatchJobStatus, api } from '../api/client'

interface Props {
  accountId: string
  currentTotal: number
  open: boolean
  onClose: (created: boolean) => void
}

// BatchCreateModal 批量创建别名: 服务端后台任务,可关闭窗口、查看进度和停止。
export default function BatchCreateModal({ accountId, currentTotal, open, onClose }: Props) {
  const [form] = Form.useForm()
  const [loading, setLoading] = useState(false)
  const [job, setJob] = useState<BatchJobStatus | null>(null)

  useEffect(() => {
    if (!open) return
    let cancelled = false
    api
      .batchStatus(accountId)
      .then((st) => {
        if (!cancelled && st.status !== 'idle') setJob(st)
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [open, accountId])

  useEffect(() => {
    if (!open || job?.status !== 'running') return
    const timer = window.setInterval(() => {
      api
        .batchStatus(accountId)
        .then((st) => setJob(st.status === 'idle' ? null : st))
        .catch(() => {})
    }, 2500)
    return () => window.clearInterval(timer)
  }, [open, accountId, job?.status])

  const submit = async (values: { target_total: number; daily_max: number; label_prefix?: string }) => {
    setLoading(true)
    try {
      const st = await api.startBatch(accountId, values.target_total, values.daily_max, values.label_prefix || '')
      setJob(st)
      form.resetFields()
      message.success('任务已开始,关闭弹窗也会在服务端继续')
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setLoading(false)
    }
  }

  const stop = async () => {
    try {
      setJob(await api.stopBatch(accountId))
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const close = () => {
    const created = (job?.succeeded || 0) > 0
    setJob(null)
    form.resetFields()
    onClose(created)
  }

  const showJob = job != null && job.status !== 'idle'
  const running = job?.status === 'running'
  const percent =
    job && job.target_total > 0
      ? Math.min(100, Math.round((job.account_total / job.target_total) * 100))
      : job && job.total > 0
        ? Math.min(100, Math.round((job.done / job.total) * 100))
        : 0
  const nextRun = job?.next_run_at ? new Date(job.next_run_at) : null
  const totalTiers = [100, 200, 300, 400, 500]
  const dailyTiers = [10, 20, 30, 35, 40, 50]
  const defaultTarget = totalTiers.find((v) => v > currentTotal) || 500

  return (
    <Modal
      title="批量创建别名"
      open={open}
      onCancel={close}
      onOk={() => form.submit()}
      okText="开始创建"
      confirmLoading={loading}
      width={640}
      destroyOnClose
      footer={
        showJob
          ? [
              <Button key="new" onClick={() => setJob(null)} disabled={running}>
                新建任务
              </Button>,
              running ? (
                <Button key="stop" danger onClick={stop}>
                  停止任务
                </Button>
              ) : null,
              <Button key="close" type="primary" onClick={close}>
                关闭
              </Button>,
            ]
          : undefined
      }
    >
      {!showJob ? (
        <Form
          form={form}
          layout="vertical"
          onFinish={submit}
          initialValues={{ target_total: defaultTarget, daily_max: 35, label_prefix: '' }}
        >
          <Form.Item
            name="target_total"
            label="目标总数 (含已有)"
            rules={[{ required: true, message: '请选择目标总数' }]}
            extra={`当前已有 ${currentTotal} 个。创建到该总数为止,单账号上限 700 个。`}
          >
            <Select
              options={totalTiers.map((v) => ({ value: v, label: `${v} 个`, disabled: v <= currentTotal }))}
            />
          </Form.Item>
          <Form.Item
            name="daily_max"
            label="每天目标"
            rules={[{ required: true, message: '请选择每天目标' }]}
            extra="每天最多创建多少个;滚动 24 小时有效尝试上限与每天目标相同;连接 iCloud 失败不占用额度。间隔仍为 12–25 分钟随机,30 分钟最多 3 个,每 4 个休息 40–80 分钟。"
          >
            <Select options={dailyTiers.map((v) => ({ value: v, label: `${v} 个/天` }))} />
          </Form.Item>
          <Form.Item name="label_prefix" label="标签前缀 (可选)" extra="自动追加序号,例如「注册 1」「注册 2」">
            <Input placeholder="例如: 注册" />
          </Form.Item>
        </Form>
      ) : (
        <Space direction="vertical" size={12} style={{ width: '100%' }}>
          <Progress
            percent={percent}
            status={job?.status === 'failed' ? 'exception' : running ? 'active' : 'success'}
          />
          <div>
            账号现有 {job?.account_total} 个,目标 {job?.target_total || '-'},每天上限 {job?.daily_max || '-'},24 小时有效尝试{' '}
            {job?.rolling_24h}/{job?.rolling_max};本任务已处理{' '}
            {job?.done}/{job?.total},成功 {job?.succeeded},失败 {job?.failed}
          </div>
          {running && (
            <Alert
              type="info"
              showIcon
              message="任务在服务端运行,关闭此窗口不会中断"
              description={
                <>
                  <div>今天已创建 {job?.today} 个。</div>
                  <div>
                    {job?.message ||
                      '按 12–25 分钟随机间隔、每 4 个休息一次的保守节奏创建。'}
                  </div>
                  {nextRun && <div>下次尝试:{nextRun.toLocaleString('zh-CN')}</div>}
                  <div>任务状态已落盘,面板重启后会自动恢复(前提是 Cookie 仍有效)。</div>
                </>
              }
            />
          )}
          {job?.status === 'failed' && (
            <Alert type="error" showIcon message={job.message || '任务失败'} />
          )}
          {job?.status === 'stopped' && <Alert type="warning" showIcon message="任务已停止" />}
          {job?.status === 'completed' && (
            <Alert type="success" showIcon message={`完成:成功 ${job.succeeded} 个`} />
          )}
          <Table
            rowKey="index"
            size="small"
            pagination={false}
            scroll={{ y: 300 }}
            dataSource={job?.results || []}
            columns={[
              { title: '#', dataIndex: 'index', width: 50 },
              { title: '标签', dataIndex: 'label' },
              {
                title: '结果',
                key: 'result',
                render: (_, r) =>
                  r.success ? <Tag color="success">{r.email}</Tag> : <Tag color="error">{r.error}</Tag>,
              },
            ]}
          />
        </Space>
      )}
    </Modal>
  )
}
