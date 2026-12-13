// A same-origin entry bridge for Sub2's native administrator-only custom sidebar menu.
(async () => {
  'use strict';
  const login='/login?redirect=%2Fadmin%2Fdashboard&auto_supply=1';
  const token=localStorage.getItem('auth_token');
  const go=path=>window.top.location.replace(path);
  if(!token){go(login);return;}
  try{
    const response=await fetch('/auto-supply/api/session',{method:'POST',credentials:'same-origin',
      headers:{'Content-Type':'application/json','X-Panel-Request':'1','Authorization':'Bearer '+token},body:'{}'});
    if(response.ok)go('/auto-supply/');
    else if(response.status===403)go('/auto-supply/forbidden');
    else if(response.status===401)go(login);
    else document.querySelector('#entry-status').textContent='登录验证暂未完成，请刷新重试。';
  }catch{document.querySelector('#entry-status').textContent='登录验证暂未完成，请刷新重试。';}
})();
