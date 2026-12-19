import { useEffect, useState } from 'react'
import { Alert, Button, Input, InputNumber, Modal, Space, Switch, message } from 'antd'
import { NotifySettings, api } from '../api/client'

interface Props {
  open: boolean
  onClose: () => void
}

interface FormState {
  enabled: boolean
  bot_token: string
  chat_id: string
  feishu_webhook: string
  proxy: string
  progress_every: number
  notify_errors: boolean
}

const initial: FormState = {
  enabled: false,
  bot_token: '',
  chat_id: '',
  feishu_webhook: '',
  proxy: '',
  progress_every: 10,
  notify_errors: true,
}

// NotifySettingsModal：Telegram 与飞书机器人通知配置（可单通道或双发）。
export default function NotifySettingsModal({ open, onClose }: Props) {
  const [form, setForm] = useState<FormState>(initial)
  const [meta, setMeta] = useState<NotifySettings | null>(null)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)

  useEffect(() => {
    if (!open) return
    api
      .getNotifySettings()
      .then((st) => {
        setMeta(st)
        setForm({
          enabled: st.enabled,
          bot_token: '',
          chat_id: st.chat_id,
          feishu_webhook: '',
          proxy: st.proxy,
          progress_every: st.progress_every,
          notify_errors: st.notify_errors,
        })
      })
      .catch((e) => message.error((e as Error).message))
  }, [open])

  const set = <K extends keyof FormState>(key: K, value: FormState[K]) =>
    setForm((prev) => ({ ...prev, [key]: value }))

  const save = async (opts: { clearToken?: boolean; clearFeishu?: boolean } = {}) => {
    setSaving(true)
    try {
      await api.updateNotifySettings({
        ...form,
        clear_token: !!opts.clearToken,
        clear_feishu_webhook: !!opts.clearFeishu,
      })
      message.success('通知配置已保存')
      const st = await api.getNotifySettings()
      setMeta(st)
      setForm((prev) => ({ ...prev, bot_token: '', feishu_webhook: '' }))
      if (!opts.clearToken && !opts.clearFeishu) onClose()
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setSaving(false)
    }
  }

  const test = async () => {
    setTesting(true)
    try {
      await api.updateNotifySettings({ ...form })
      setMeta(await api.getNotifySettings())
      setForm((prev) => ({ ...prev, bot_token: '', feishu_webhook: '' }))
      await api.testNotify()
      message.success('测试消息已发送，请检查 Telegram / 飞书')
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setTesting(false)
    }
  }

  return (
    <Modal
      title="通知设置（Telegram + 飞书）"
      open={open}
      onCancel={onClose}
      width={560}
      destroyOnClose
      footer={[
        <Button key="cancel" onClick={onClose}>
          取消
        </Button>,
        <Button key="test" loading={testing} onClick={test}>
          保存并测试
        </Button>,
        <Button key="save" type="primary" loading={saving} onClick={() => save()}>
          保存
        </Button>,
      ]}
    >
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          message="Telegram 在国内通常需要代理才能访问；飞书机器人 Webhook 可直接使用。两个通道可只填一个，也可同时填写实现双发：保留 Telegram 的同时同步发到飞书群。"
        />

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <span>启用通知</span>
          <Switch checked={form.enabled} onChange={(v) => set('enabled', v)} />
        </div>

        <div>
          <div style={{ marginBottom: 5 }}>Bot Token</div>
          <Input.Password
            value={form.bot_token}
            onChange={(e) => set('bot_token', e.target.value)}
            placeholder={
              meta?.bot_token_set
                ? `已配置 ${meta.bot_token_masked || ''}，留空不修改`
                : '在 Telegram @BotFather 创建机器人后获取'
            }
          />
          {meta?.bot_token_set && (
            <Button size="small" danger type="link" onClick={() => save({ clearToken: true })} style={{ paddingLeft: 0 }}>
              清除已保存的 Token
            </Button>
          )}
        </div>

        <div>
          <div style={{ marginBottom: 5 }}>Chat ID</div>
          <Input
            value={form.chat_id}
            onChange={(e) => set('chat_id', e.target.value)}
            placeholder="你的用户 ID、群 ID，或 @channelusername"
          />
          <div style={{ color: '#8a91a3', fontSize: 12, marginTop: 4 }}>
            可私聊 @userinfobot 获取自己的 Chat ID；群组需要把机器人拉进群。
          </div>
        </div>

        <div>
          <div style={{ marginBottom: 5 }}>飞书机器人 Webhook URL（可选）</div>
          <Input.Password
            value={form.feishu_webhook}
            onChange={(e) => set('feishu_webhook', e.target.value)}
            placeholder={
              meta?.feishu_webhook_set
                ? '已配置飞书 Webhook，留空不修改'
                : '在飞书群添加自定义机器人后复制 Webhook 地址'
            }
          />
          {meta?.feishu_webhook_set && (
            <Button size="small" danger type="link" onClick={() => save({ clearFeishu: true })} style={{ paddingLeft: 0 }}>
              清除已保存的飞书 Webhook
            </Button>
          )}
          <div style={{ color: '#8a91a3', fontSize: 12, marginTop: 4 }}>
            飞书群 → 设置 → 群机器人 → 添加机器人 → 自定义机器人，复制 Webhook 地址。
          </div>
        </div>

        <div>
          <div style={{ marginBottom: 5 }}>代理（可选）</div>
          <Input
            value={form.proxy}
            onChange={(e) => set('proxy', e.target.value)}
            placeholder="http://127.0.0.1:7890 或 socks5://user:pass@host:1080"
          />
        </div>

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <span>每成功多少个推送一次进度</span>
          <InputNumber
            min={1}
            max={100}
            value={form.progress_every}
            onChange={(v) => set('progress_every', Number(v) || 10)}
            style={{ width: 110 }}
          />
        </div>

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <span>推送限流、连接失败和会话失效</span>
          <Switch checked={form.notify_errors} onChange={(v) => set('notify_errors', v)} />
        </div>
      </Space>
    </Modal>
  )
}
