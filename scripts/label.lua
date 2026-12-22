-- Model calls can outlive an edit or a moderation decision. Only label
-- the version the model actually read, while it is still under review.
local p, id, version, label = unpack(ARGV)
local item = p..'i:'..id
if redis.call('ZSCORE',p..'check',id) and
   redis.call('HEXISTS',p..'reasons:'..id,'privacy') == 0 and
   (redis.call('HGET',item,'version') or '0') == version then
    redis.call('HSET',item,'review',label)
end
return 'ok'
