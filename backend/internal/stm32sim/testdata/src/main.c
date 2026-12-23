#include "hal.h"
#include <stdio.h>
#include <math.h>
#include <string.h>
UART_HandleTypeDef hu; TIM_HandleTypeDef ht1, ht3; ADC_HandleTypeDef ha; I2C_HandleTypeDef hi;
volatile uint32_t ups; volatile float sink;
int _write(int fd, char *p, int n){ HAL_UART_Transmit(&hu,(uint8_t*)p,n,100); return n; }
void SysTick_Handler(void){ HAL_IncTick(); }
void Error_Handler(void){ printf("ERR\r\n"); __disable_irq(); while(1); }
static void pin(GPIO_TypeDef*g,uint32_t p,uint32_t mode,uint32_t af){
  GPIO_InitTypeDef i={0}; i.Pin=p;i.Mode=mode;i.Pull=GPIO_NOPULL;i.Speed=GPIO_SPEED_FREQ_HIGH;
#ifndef STM32F1
  i.Alternate=af;
#endif
  HAL_GPIO_Init(g,&i);
}
DMA_HandleTypeDef hd;
void USART2_IRQHandler(void){ HAL_UART_IRQHandler(&hu); }
void dmairq(void){ HAL_DMA_IRQHandler(&hd); }
#include "board.h"
void TIM3_H(void){ HAL_TIM_IRQHandler(&ht3); }
void HAL_TIM_PeriodElapsedCallback(TIM_HandleTypeDef*h){ if(h==&ht3) ups++; }
int main(void){
  HAL_Init(); clock();
  __HAL_RCC_GPIOA_CLK_ENABLE(); __HAL_RCC_GPIOB_CLK_ENABLE(); __HAL_RCC_GPIOC_CLK_ENABLE(); __HAL_RCC_TIM1_CLK_ENABLE(); __HAL_RCC_TIM3_CLK_ENABLE(); __HAL_RCC_USART2_CLK_ENABLE(); __HAL_RCC_I2C1_CLK_ENABLE();
  pin(GPIOA,GPIO_PIN_2,GPIO_MODE_AF_PP,AF_U2);
  hu.Instance=USART2; hu.Init.BaudRate=115200; hu.Init.WordLength=UART_WORDLENGTH_8B; hu.Init.StopBits=UART_STOPBITS_1; hu.Init.Mode=UART_MODE_TX_RX; if(HAL_UART_Init(&hu)) Error_Handler();
  printf("boot %lu\r\n",HAL_RCC_GetSysClockFreq());
  pin(GPIOC,GPIO_PIN_13,GPIO_MODE_OUTPUT_PP,0); pin(GPIOB,GPIO_PIN_12,GPIO_MODE_OUTPUT_PP,0);
  uint32_t tclk=HAL_RCC_GetPCLK1Freq(); if(tclk!=HAL_RCC_GetHCLKFreq()) tclk*=2;
  /* TIM1: 20 kHz-ish PWM, 35% on CH1 (PA8) */
  ht1.Instance=TIM1; ht1.Init.Prescaler=0; ht1.Init.CounterMode=TIM_COUNTERMODE_UP; ht1.Init.Period=HAL_RCC_GetHCLKFreq()/20000-1; ht1.Init.AutoReloadPreload=TIM_AUTORELOAD_PRELOAD_ENABLE;
  if(HAL_TIM_PWM_Init(&ht1)) Error_Handler();
  TIM_OC_InitTypeDef oc={0}; oc.OCMode=TIM_OCMODE_PWM1; oc.OCPolarity=TIM_OCPOLARITY_HIGH; oc.OCNPolarity=TIM_OCNPOLARITY_HIGH; oc.Pulse=(ht1.Init.Period+1)*35/100;
  if(HAL_TIM_PWM_ConfigChannel(&ht1,&oc,TIM_CHANNEL_1)) Error_Handler();
  pin(GPIOA,GPIO_PIN_8,GPIO_MODE_AF_PP,AF_T1); HAL_TIM_PWM_Start(&ht1,TIM_CHANNEL_1);
  /* TIM3: 1 kHz, update interrupt + 80% on CH1 (PA6) */
  ht3.Instance=TIM3; ht3.Init.Prescaler=tclk/1000000-1; ht3.Init.Period=999; if(HAL_TIM_PWM_Init(&ht3)) Error_Handler();
  oc.Pulse=800; HAL_TIM_PWM_ConfigChannel(&ht3,&oc,TIM_CHANNEL_1); pin(GPIOA,GPIO_PIN_6,GPIO_MODE_AF_PP,AF_T3); HAL_TIM_PWM_Start(&ht3,TIM_CHANNEL_1);
  HAL_NVIC_SetPriority(TIM3_IRQN,1,0); HAL_NVIC_EnableIRQ(TIM3_IRQN); __HAL_TIM_ENABLE_IT(&ht3,TIM_IT_UPDATE);
  i2c_init(); pin(GPIOB,GPIO_PIN_6,GPIO_MODE_AF_OD,AF_I2C);
  printf("i2c %d ",HAL_I2C_Init(&hi)); printf("ready %d\r\n",HAL_I2C_IsDeviceReady(&hi,0x3c<<1,2,10));
  printf("adc %d\r\n", adc());
  float s=0; for(int i=1;i<50;i++) s+=sinf(i)*sqrtf(i); sink=s; printf("float %d\r\n",(int)(s*1000));
#ifdef DMA_TX
  { static char m[]="sent by DMA\r\n"; dma_init(); if(HAL_UART_Transmit_DMA(&hu,(uint8_t*)m,sizeof m-1)) Error_Handler(); uint32_t t=HAL_GetTick(); while(hu.gState!=HAL_UART_STATE_READY && HAL_GetTick()-t<500); printf("dma %s\r\n",hu.gState==HAL_UART_STATE_READY?"done":"TIMEOUT"); }
#endif
  uint32_t u0=ups; HAL_Delay(100); printf("100ms: %lu updates\r\n",ups-u0);
  for(int k=0;k<8;k++){ HAL_GPIO_TogglePin(GPIOC,GPIO_PIN_13); HAL_Delay(100);} printf("t=%lu\r\n",HAL_GetTick());
  while(1){ __WFI(); }
}
