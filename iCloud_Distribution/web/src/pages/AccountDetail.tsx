import { useEffect, useState } from 'react'
import { useParams } from 'react-router-dom'
import dayjs from 'dayjs'
import { Alert, Button, Card, Form, Input, Modal, Popconfirm, Select, Space, Table, Tabs, Tag, Tooltip, Typography, message } from 'antd'
import { CopyOutlined, LinkOutlined, MailOutlined, PlusOutlined, SearchOutlined, ShareAltOutlined, ThunderboltOutlined } from '@ant-design/icons'
import { Account, Alias, BatchJobStatus, api } from '../api/client'
import PageLayout from '../components/PageLayout'
import AutoLoginModal from '../components/AutoLoginModal'
import BatchCreateModal from '../components/BatchCreateModal'
import MailReader from '../components/MailReader'
import ShareModal from '../components/ShareModal'
import { copyText } from '../utils/clipboard'

// AccountDetailPage 账号详情: 别名管理 + 收件箱 + 账号设置。
export default function AccountDetailPage({ onLogout }: { onLogout: () => void }) {
  const { id = '' } = useParams()
  const [account, setAccount] = useState<Account | null>(null)
  const [aliases, setAliases] = useState<Alias[]>([])
  const [loading, setLoading] = useState(false)
  const [tab, setTab] = useState('aliases')
  const [mailAlias, setMailAlias] = useState('')
  const [loginOpen, setLoginOpen] = useState(false)
  const [batchOpen, setBatchOpen] = useState(false)
  const [pwdOpen, setPwdOpen] = useState(false)
  const [shareOpen, setShareOpen] = useState(false)
  const [newLabel, setNewLabel] = useState('')
  const [creating, setCreating] = useState(false)
  const [aliasQuery, setAliasQuery] = useState('')
  const [sortMode, setSortMode] = useState<'old' | 'new' | 'active' | 'label'>('old')
  const [pwdForm] = Form.useForm()
  const [actionTarget, setActionTarget] = useState<{ type: 'deactivate' | 'delete'; alias: Alias } | null>(null)
  const [actionPassword, setActionPassword] = useState('')
  const [actionLoading, setActionLoading] = useState(false)
  const [jobStatus, setJobStatus] = useState<BatchJobStatus | null>(null)
  const [cookieOpen, setCookieOpen] = useState(false)
  const [cookieText, setCookieText] = useState('')
  const [cookieLoading, setCookieLoading] = useState(false)

  const submitAction = async () => {
    if (!actionTarget) return
    if (!actionPassword) {
      message.warning('请输入面板管理员密码')
      return
    }
    setActionLoading(true)
    try {
      if (actionTarget.type === 'deactivate') {
        await api.deactivateAlias(id, actionTarget.alias.anonymousId, actionPassword)
        message.success('已停用')
      } else {
        await api.deleteAlias(id, actionTarget.alias.anonymousId, actionPassword)
        message.success('已删除')
      }
      setActionTarget(null)
      setActionPassword('')
      loadAliases()
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setActionLoading(false)
    }
  }

  const loadAccount = async () => {
    try {
      const list = await api.listAccounts()
      setAccount(list.find((a) => a.id === id) || null)
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const loadAliases = async () => {
    setLoading(true)
    try {
      const res = await api.listAliases(id)
      setAliases(res.aliases || [])
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    loadAccount()
    loadAliases()
  }, [id])

  useEffect(() => {
    let cancelled = false
    const loadStatus = () => {
      api
        .batchStatus(id)
        .then((st) => {
          if (!cancelled) setJobStatus(st.status === 'idle' ? null : st)
        })
        .catch(() => {})
    }
    loadStatus()
    const timer = window.setInterval(loadStatus, 15000)
    return () => {
      cancelled = true
      window.clearInterval(timer)
    }
  }, [id])

  const createOne = async () => {
    if (creating) return // 防重复点击 (创建耗时数秒,重复点击会产生多个别名)
    setCreating(true)
    try {
      const res = await api.createAlias(id, newLabel.trim())
      message.success(`已创建: ${res.email}`)
      setNewLabel('')
      loadAliases()
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setCreating(false)
    }
  }

  const shareAlias = async (a: Alias) => {
    try {
      const res = await api.createShare(id, a.email, a.label)
      const url = `${window.location.origin}${res.url}`
      if (await copyText(url)) {
        message.success(`分享链接已复制: ${url}`)
      } else {
        message.warning(`分享链接已创建，但自动复制失败，请手动复制: ${url}`)
      }
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const setAppPassword = async (values: { icloud_email: string; app_password: string }) => {
    try {
      await api.setAppPassword(id, values.icloud_email, values.app_password)
      message.success('App 专用密码已设置并验证通过')
      Modal.success({
        title: 'IMAP 设置成功',
        content: '已通过 imap.mail.me.com 验证，收件箱现在可以读取完整正文和验证码。',
      })
      setPwdOpen(false)
      pwdForm.resetFields()
      loadAccount()
    } catch (e) {
      message.error((e as Error).message)
    }
  }

  const updateCookie = async () => {
    if (!cookieText.trim()) {
      message.warning('请粘贴整段 cURL 或 Cookie Header')
      return
    }
    setCookieLoading(true)
    try {
      await api.updateCookiesRaw(id, cookieText.trim())
      message.success('Cookie 已更新并校验通过')
      setCookieOpen(false)
      setCookieText('')
      loadAccount()
      loadAliases()
    } catch (e) {
      message.error((e as Error).message)
    } finally {
      setCookieLoading(false)
    }
  }

  const viewMail = (alias: string) => {
    setMailAlias(alias)
    setTab('inbox')
  }

  // 按邮箱地址/标签过滤别名 (本地即时过滤)
  const filteredAliases = aliasQuery.trim()
    ? aliases.filter((a) => {
        const q = aliasQuery.trim().toLowerCase()
        return a.email.toLowerCase().includes(q) || (a.label || '').toLowerCase().includes(q)
      })
    : aliases

  const aliasTime = (v?: string) => {
    if (!v) return Number.MAX_SAFE_INTEGER
    const n = Number(v)
    if (Number.isFinite(n) && n > 0) return n
    const t = Date.parse(v)
    return Number.isNaN(t) ? Number.MAX_SAFE_INTEGER : t
  }
  const sortedAliases = [...filteredAliases].sort((a, b) => {
    if (sortMode === 'active') {
      if (a.active !== b.active) return a.active ? -1 : 1
      return a.email.localeCompare(b.email)
    }
    if (sortMode === 'label') {
      return (a.label || '').localeCompare(b.label || '') || a.email.localeCompare(b.email)
    }
    const ta = aliasTime(a.createdAt)
    const tb = aliasTime(b.createdAt)
    if (ta !== tb) return sortMode === 'old' ? ta - tb : tb - ta
    return a.email.localeCompare(b.email)
  })

  return (
    <PageLayout title={account ? `账号: ${account.name}` : '账号详情'} onLogout={onLogout}>
      {jobStatus?.status === 'failed' && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16, borderRadius: 10 }}
          message="批量任务已暂停"
          description={jobStatus.message || '任务失败,请检查账号或重新授权'}
          action={
            <Space direction="vertical" size={4}>
              <Button size="small" type="primary" onClick={() => setLoginOpen(true)}>
                重新授权
              </Button>
              <Button size="small" onClick={() => setBatchOpen(true)}>
                查看任务
              </Button>
            </Space>
          }
        />
      )}
      <Card
        size="small"
        className="hme-card" style={{ marginBottom: 16 }}
        title={
          <Space>
            <span>{account?.real_email || account?.icloud_email || id}</span>
            {account?.status === 'active' ? <Tag color="success">正常</Tag> : <Tag color="warning">{account?.status}</Tag>}
            {account?.imap_configured ? <Tag color="blue">IMAP 已配置</Tag> : <Tag>IMAP 未配置</Tag>}
            {aliases[0]?.forwardTo && (
              <Tooltip title="HME 别名邮件的转发目标 (账号级设置)">
                <Tag color="blue">转发至 {aliases[0].forwardTo}</Tag>
              </Tooltip>
            )}
          </Space>
        }
        extra={
          <Space>
            <Button icon={<ThunderboltOutlined />} type="primary" ghost onClick={() => setLoginOpen(true)}>
              自动授权
            </Button>
            <Button onClick={() => setPwdOpen(true)}>设置 App 密码</Button>
            <Button onClick={() => setCookieOpen(true)}>更新 Cookie</Button>
            <Popconfirm
              title="把所有别名的转发地址改为 iCloud 邮箱?"
              description="改后别名邮件进入 iCloud 收件箱,面板可直接读取"
              onConfirm={() =>
                api
                  .setForwardTo(id, account?.icloud_email || '')
                  .then(() => {
                    message.success('转发地址已修改')
                    loadAliases()
                  })
                  .catch((e) => message.error((e as Error).message))
              }
            >
              <Button disabled={!account?.icloud_email}>转发至 iCloud 邮箱</Button>
            </Popconfirm>
          </Space>
        }
      />

      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          {
            key: 'aliases',
            label: `别名管理 (${aliases.length})`,
            children: (
              <Card
                size="small"
                className="hme-card"
                extra={
                  <Space wrap>
                    <Select
                      value={sortMode}
                      onChange={setSortMode}
                      style={{ width: 170 }}
                      options={[
                        { value: 'old', label: '创建时间 旧→新' },
                        { value: 'new', label: '创建时间 新→旧' },
                        { value: 'active', label: '启用优先 + 邮箱' },
                        { value: 'label', label: '按标签' },
                      ]}
                    />
                    <Input
                      placeholder="搜索邮箱 / 标签"
                      prefix={<SearchOutlined style={{ color: '#bbb' }} />}
                      allowClear
                      style={{ width: 200 }}
                      value={aliasQuery}
                      onChange={(e) => setAliasQuery(e.target.value)}
                    />
                    <Input
                      placeholder="标签 (可选)"
                      style={{ width: 140 }}
                      value={newLabel}
                      onChange={(e) => setNewLabel(e.target.value)}
                      onPressEnter={createOne}
                    />
                    <Button type="primary" icon={<PlusOutlined />} loading={creating} onClick={createOne}>
                      {creating ? '创建中...' : '新建别名'}
                    </Button>
                    <Button onClick={() => setBatchOpen(true)}>批量创建</Button>
                    <Button icon={<LinkOutlined />} onClick={() => setShareOpen(true)}>
                      分享链接
                    </Button>
                  </Space>
                }
              >
                <Table
                  rowKey="anonymousId"
                  size="small"
                  loading={loading}
                  dataSource={sortedAliases}
                  pagination={{ pageSize: 20 }}
                  columns={[
                    {
                      title: '邮箱地址',
                      dataIndex: 'email',
                      render: (v: string) => (
                        <Space>
                          {v}
                          <Tooltip title="复制">
                            <Button
                              size="small"
                              type="text"
                              icon={<CopyOutlined />}
                              onClick={async () => {
                                if (await copyText(v)) {
                                  message.success('已复制')
                                } else {
                                  message.error('复制失败，请手动选择复制')
                                }
                              }}
                            />
                          </Tooltip>
                        </Space>
                      ),
                    },
                    {
                      title: '标签',
                      dataIndex: 'label',
                      render: (v: string, a: Alias) => (
                        <Typography.Text
                          editable={{
                            tooltip: '修改标签',
                            onChange: (next) => {
                              const label = next.trim()
                              if (label === (a.label || '')) return
                              api
                                .updateAliasLabel(id, a.anonymousId, label)
                                .then(() => {
                                  message.success('标签已更新')
                                  loadAliases()
                                })
                                .catch((e) => message.error((e as Error).message))
                            },
                          }}
                        >
                          {v || '-'}
                        </Typography.Text>
                      ),
                    },
                    {
                      title: '注册时间',
                      dataIndex: 'createdAt',
                      width: 150,
                      render: (v: string) => {
                        if (!v) return '-'
                        const n = Number(v)
                        const d = Number.isFinite(n) && n > 0 ? dayjs(n) : dayjs(v)
                        return d.isValid() ? d.format('YYYY-MM-DD HH:mm') : '-'
                      },
                    },
                    {
                      title: '状态',
                      dataIndex: 'active',
                      render: (v: boolean) => (v ? <Tag color="success">启用</Tag> : <Tag>停用</Tag>),
                    },
                    {
                      title: '操作',
                      key: 'actions',
                      render: (_, a) => (
                        <Space>
                          <Button size="small" icon={<MailOutlined />} onClick={() => viewMail(a.email)}>
                            邮件
                          </Button>
                          <Button size="small" icon={<ShareAltOutlined />} onClick={() => shareAlias(a)}>
                            分享
                          </Button>
                          {a.active ? (
                            <Button
                              size="small"
                              onClick={() => {
                                setActionPassword('')
                                setActionTarget({ type: 'deactivate', alias: a })
                              }}
                            >
                              停用
                            </Button>
                          ) : (
                            <Button size="small" onClick={() => api.reactivateAlias(id, a.anonymousId).then(loadAliases)}>
                              激活
                            </Button>
                          )}
                          <Button
                            size="small"
                            danger
                            onClick={() => {
                              setActionPassword('')
                              setActionTarget({ type: 'delete', alias: a })
                            }}
                          >
                            删除
                          </Button>
                        </Space>
                      ),
                    },
                  ]}
                />
              </Card>
            ),
          },
          {
            key: 'inbox',
            label: '收件箱',
            children: (
              <Card size="small" className="hme-card">
                <Space style={{ marginBottom: 16 }}>
                  <span>邮件范围:</span>
                  <Select
                    style={{ width: 320 }}
                    showSearch
                    optionFilterProp="label"
                    placeholder="搜索邮箱或标签"
                    value={mailAlias}
                    onChange={setMailAlias}
                    options={[
                      { value: '', label: '整个收件箱' },
                      ...aliases.map((a) => ({ value: a.email, label: `${a.email}${a.label ? ` (${a.label})` : ''}` })),
                    ]}
                  />
                  {mailAlias && (
                    <Button
                      icon={<ShareAltOutlined />}
                      onClick={() => shareAlias(aliases.find((a) => a.email === mailAlias) || { email: mailAlias } as Alias)}
                    >
                      分享此邮箱
                    </Button>
                  )}
                </Space>
                <MailReader key={mailAlias} accountId={id} alias={mailAlias} />
              </Card>
            ),
          },
        ]}
      />

      {loginOpen && (
        <AutoLoginModal
          accountId={id}
          accountName={account?.name || id}
          open
          onClose={(refreshed) => {
            setLoginOpen(false)
            if (refreshed) loadAccount()
          }}
        />
      )}
      <BatchCreateModal
        accountId={id}
        currentTotal={account?.alias_total ?? aliases.length}
        open={batchOpen}
        onClose={(created) => {
          setBatchOpen(false)
          if (created) loadAliases()
        }}
      />
      <ShareModal accountId={id} open={shareOpen} onClose={() => setShareOpen(false)} />

      <Modal
        title="更新 Cookie"
        open={cookieOpen}
        onCancel={() => setCookieOpen(false)}
        onOk={updateCookie}
        confirmLoading={cookieLoading}
        okText="校验并保存"
        destroyOnClose
      >
        <p style={{ color: '#6b7280', fontSize: 13 }}>
          从 Chrome 的 HME 请求复制整段 cURL，或直接粘贴 Cookie Header。保存前会先校验会话。
        </p>
        <Input.TextArea
          rows={7}
          value={cookieText}
          onChange={(e) => setCookieText(e.target.value)}
          placeholder="curl 'https://...' -H 'cookie: ...'  或  X-APPLE-WEBAUTH-TOKEN=..."
        />
      </Modal>

      <Modal
        title={actionTarget?.type === 'delete' ? '确认删除别名' : '确认停用别名'}
        open={!!actionTarget}
        onCancel={() => {
          setActionTarget(null)
          setActionPassword('')
        }}
        onOk={submitAction}
        okText={actionTarget?.type === 'delete' ? '确认删除' : '确认停用'}
        okButtonProps={{ danger: actionTarget?.type === 'delete' }}
        confirmLoading={actionLoading}
        destroyOnClose
      >
        <p>别名：{actionTarget?.alias.email}</p>
        {actionTarget?.type === 'delete' ? (
          <p style={{ color: '#cf1322' }}>删除后不可恢复，请谨慎操作。</p>
        ) : (
          <p>停用后该地址会停止收信，可以再启用。</p>
        )}
        <Input.Password
          value={actionPassword}
          onChange={(e) => setActionPassword(e.target.value)}
          placeholder="请输入操作密码（也可用面板管理员密码）"
          onPressEnter={submitAction}
          autoFocus
        />
      </Modal>

      <Modal
        title="设置 App 专用密码 (IMAP 读邮件)"
        open={pwdOpen}
        onCancel={() => setPwdOpen(false)}
        onOk={() => pwdForm.submit()}
        destroyOnClose
      >
        <Form form={pwdForm} layout="vertical" onFinish={setAppPassword}>
          <Form.Item name="icloud_email" label="iCloud 邮箱" rules={[{ required: true, message: '必填' }]}>
            <Input placeholder="you@icloud.com" />
          </Form.Item>
          <Form.Item
            name="app_password"
            label="App 专用密码"
            rules={[{ required: true, message: '必填' }]}
            extra="在 appleid.apple.com → 登录和安全 → App 专用密码 生成"
          >
            <Input.Password placeholder="xxxx-xxxx-xxxx-xxxx" />
          </Form.Item>
        </Form>
      </Modal>
    </PageLayout>
  )
}
